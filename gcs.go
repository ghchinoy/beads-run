package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/iterator"
)

// gcsLocation is a parsed gs:// URI: a bucket plus an optional object prefix.
type gcsLocation struct {
	Bucket string
	// Prefix is empty or ends with "/".
	Prefix string
}

// parseGCSURI parses a URI such as "gs://my-bucket/base-folder" into its
// bucket ("my-bucket") and normalized prefix ("base-folder/").
func parseGCSURI(uri string) (gcsLocation, error) {
	rest, ok := strings.CutPrefix(uri, "gs://")
	if !ok {
		return gcsLocation{}, fmt.Errorf("GCS URI %q must start with gs://", uri)
	}
	bucket, prefix, _ := strings.Cut(rest, "/")
	if bucket == "" {
		return gcsLocation{}, fmt.Errorf("GCS URI %q has no bucket", uri)
	}
	prefix = strings.Trim(prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return gcsLocation{Bucket: bucket, Prefix: prefix}, nil
}

// ProjectURI returns the Dolt remote URI for projectID under l.
func (l gcsLocation) ProjectURI(projectID string) string {
	return "gs://" + l.Bucket + "/" + l.Prefix + projectID
}

// ManifestObject returns the object path of the Dolt remote manifest for
// projectID within l.Bucket.
func (l gcsLocation) ManifestObject(projectID string) string {
	return l.Prefix + projectID + "/manifest"
}

// gcsProjectLister lists the project "directories" directly under a GCS
// location.
type gcsProjectLister struct {
	client *storage.Client
	loc    gcsLocation
}

// ListProjects returns the names of the immediate sub-prefixes of the
// lister's location.
func (l *gcsProjectLister) ListProjects(ctx context.Context) ([]string, error) {
	it := l.client.Bucket(l.loc.Bucket).Objects(ctx, &storage.Query{
		Prefix:    l.loc.Prefix,
		Delimiter: "/",
	})
	var projects []string
	for {
		attrs, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return projects, nil
		}
		if err != nil {
			return nil, fmt.Errorf("listing gs://%s/%s: %w", l.loc.Bucket, l.loc.Prefix, err)
		}
		if attrs.Prefix == "" {
			continue // A plain object, not a sub-directory.
		}
		name := strings.TrimSuffix(strings.TrimPrefix(attrs.Prefix, l.loc.Prefix), "/")
		if name != "" {
			projects = append(projects, name)
		}
	}
}

// RemoteRevision returns a version token for projectID's Dolt remote based on
// its GCS manifest object generation. Every Dolt push replaces the manifest
// object, so the generation changes whenever new commits reach the bucket.
func (l *gcsProjectLister) RemoteRevision(ctx context.Context, projectID string) (string, error) {
	obj := l.loc.ManifestObject(projectID)
	attrs, err := l.client.Bucket(l.loc.Bucket).Object(obj).Attrs(ctx)
	if err != nil {
		return "", fmt.Errorf("stat gs://%s/%s: %w", l.loc.Bucket, obj, err)
	}
	return strconv.FormatInt(attrs.Generation, 10), nil
}

// projectLister lists the federated projects that the service can serve.
type projectLister interface {
	ListProjects(ctx context.Context) ([]string, error)
}

// minRefresh bounds how often a lookup miss may force a fresh GCS listing.
const minRefresh = 5 * time.Second

// projectCatalog caches a projectLister so that per-request membership checks
// do not hit GCS every time.
type projectCatalog struct {
	lister projectLister
	ttl    time.Duration
	now    func() time.Time

	mu        sync.Mutex
	projects  []string
	fetchedAt time.Time
}

func newProjectCatalog(lister projectLister, ttl time.Duration) *projectCatalog {
	return &projectCatalog{lister: lister, ttl: ttl, now: time.Now}
}

// Projects returns the (possibly cached) list of project names.
func (c *projectCatalog) Projects(ctx context.Context) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.projects != nil && c.now().Sub(c.fetchedAt) < c.ttl {
		return c.projects, nil
	}
	return c.fetchLocked(ctx)
}

// Refresh bypasses the cache TTL and fetches a fresh list of project names.
func (c *projectCatalog) Refresh(ctx context.Context) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fetchLocked(ctx)
}

// Invalidate drops the cached project list so the next Projects call re-lists.
func (c *projectCatalog) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.projects = nil
}

// fetchLocked lists projects from the backing lister and updates the cache.
// Caller must hold c.mu.
func (c *projectCatalog) fetchLocked(ctx context.Context) ([]string, error) {
	projects, err := c.lister.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	if projects == nil {
		projects = []string{} // Cache "no projects" too.
	}
	c.projects, c.fetchedAt = projects, c.now()
	return projects, nil
}

// Contains reports whether projectID is a known project. On a miss it
// refreshes the cache (at most once per minRefresh), so newly onboarded
// projects become visible without waiting for the full TTL.
func (c *projectCatalog) Contains(ctx context.Context, projectID string) (bool, error) {
	projects, err := c.Projects(ctx)
	if err != nil {
		return false, err
	}
	if slices.Contains(projects, projectID) {
		return true, nil
	}
	if !c.expireIfOlderThan(minRefresh) {
		return false, nil
	}
	projects, err = c.Projects(ctx)
	if err != nil {
		return false, err
	}
	return slices.Contains(projects, projectID), nil
}

// expireIfOlderThan drops the cached list if it is older than age and reports
// whether it did.
func (c *projectCatalog) expireIfOlderThan(age time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now().Sub(c.fetchedAt) < age {
		return false
	}
	c.projects = nil
	return true
}
