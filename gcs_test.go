package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestParseGCSURI(t *testing.T) {
	tests := []struct {
		name    string
		uri     string
		want    gcsLocation
		wantErr bool
	}{
		{name: "bucket_only", uri: "gs://my-bucket", want: gcsLocation{Bucket: "my-bucket"}},
		{name: "bucket_trailing_slash", uri: "gs://my-bucket/", want: gcsLocation{Bucket: "my-bucket"}},
		{name: "prefix", uri: "gs://my-bucket/base", want: gcsLocation{Bucket: "my-bucket", Prefix: "base/"}},
		{name: "nested_prefix_trailing_slash", uri: "gs://b/a/c/", want: gcsLocation{Bucket: "b", Prefix: "a/c/"}},
		{name: "wrong_scheme", uri: "s3://b/a", wantErr: true},
		{name: "empty", uri: "", wantErr: true},
		{name: "no_bucket", uri: "gs:///a", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseGCSURI(tc.uri)
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("parseGCSURI(%q) error = %v, want error: %t", tc.uri, err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("parseGCSURI(%q) = %+v, want %+v", tc.uri, got, tc.want)
			}
		})
	}
}

func TestGCSLocationProjectURI(t *testing.T) {
	tests := []struct {
		loc  gcsLocation
		want string
	}{
		{loc: gcsLocation{Bucket: "b"}, want: "gs://b/proj"},
		{loc: gcsLocation{Bucket: "b", Prefix: "base/"}, want: "gs://b/base/proj"},
	}
	for _, tc := range tests {
		if got := tc.loc.ProjectURI("proj"); got != tc.want {
			t.Errorf("%+v.ProjectURI(%q) = %q, want %q", tc.loc, "proj", got, tc.want)
		}
	}
}

func TestGCSLocationManifestObject(t *testing.T) {
	tests := []struct {
		loc  gcsLocation
		want string
	}{
		{loc: gcsLocation{Bucket: "b"}, want: "proj/manifest"},
		{loc: gcsLocation{Bucket: "b", Prefix: "base/"}, want: "base/proj/manifest"},
	}
	for _, tc := range tests {
		if got := tc.loc.ManifestObject("proj"); got != tc.want {
			t.Errorf("%+v.ManifestObject(%q) = %q, want %q", tc.loc, "proj", got, tc.want)
		}
	}
}

func TestProjectCatalog_CachesWithinTTL(t *testing.T) {
	lister := &fakeLister{projects: []string{"alpha", "beta"}}
	now := time.Unix(0, 0)
	c := newProjectCatalog(lister, time.Minute)
	c.now = func() time.Time { return now }

	for range 3 {
		got, err := c.Projects(t.Context())
		if err != nil {
			t.Fatalf("c.Projects(ctx) error = %v", err)
		}
		if diff := cmp.Diff([]string{"alpha", "beta"}, got); diff != "" {
			t.Errorf("c.Projects(ctx) mismatch (-want +got):\n%s", diff)
		}
	}
	if lister.calls != 1 {
		t.Errorf("lister.calls within TTL = %d, want 1", lister.calls)
	}

	now = now.Add(2 * time.Minute)
	if _, err := c.Projects(t.Context()); err != nil {
		t.Fatalf("c.Projects(ctx) error = %v", err)
	}
	if lister.calls != 2 {
		t.Errorf("lister.calls after TTL = %d, want 2", lister.calls)
	}
}

func TestProjectCatalog_Contains(t *testing.T) {
	lister := &fakeLister{projects: []string{"alpha"}}
	now := time.Unix(0, 0)
	c := newProjectCatalog(lister, time.Hour)
	c.now = func() time.Time { return now }

	if ok, err := c.Contains(t.Context(), "alpha"); err != nil || !ok {
		t.Errorf("c.Contains(ctx, %q) = %t, %v, want true, nil", "alpha", ok, err)
	}

	// A miss right after a fetch must not re-list (bounded by minRefresh).
	lister.projects = []string{"alpha", "gamma"}
	if ok, err := c.Contains(t.Context(), "gamma"); err != nil || ok {
		t.Errorf("c.Contains(ctx, %q) immediately after fetch = %t, %v, want false, nil", "gamma", ok, err)
	}

	// After minRefresh a miss refreshes, so newly onboarded projects appear.
	now = now.Add(minRefresh)
	if ok, err := c.Contains(t.Context(), "gamma"); err != nil || !ok {
		t.Errorf("c.Contains(ctx, %q) after minRefresh = %t, %v, want true, nil", "gamma", ok, err)
	}
}

func TestProjectCatalog_PropagatesError(t *testing.T) {
	wantErr := errors.New("boom")
	c := newProjectCatalog(&fakeLister{err: wantErr}, time.Minute)
	if _, err := c.Projects(t.Context()); !errors.Is(err, wantErr) {
		t.Errorf("c.Projects(ctx) error = %v, want %v", err, wantErr)
	}
}

func TestProjectCatalog_RefreshAndInvalidate(t *testing.T) {
	lister := &fakeLister{projects: []string{"alpha"}}
	now := time.Unix(0, 0)
	c := newProjectCatalog(lister, time.Hour)
	c.now = func() time.Time { return now }

	// Seed cache.
	got, err := c.Projects(t.Context())
	if err != nil {
		t.Fatalf("c.Projects(ctx) error = %v", err)
	}
	if diff := cmp.Diff([]string{"alpha"}, got); diff != "" {
		t.Fatalf("initial c.Projects(ctx) mismatch (-want +got):\n%s", diff)
	}

	// Refresh bypasses TTL and returns newly added projects.
	lister.projects = []string{"alpha", "beta"}
	got, err = c.Refresh(t.Context())
	if err != nil {
		t.Fatalf("c.Refresh(ctx) error = %v", err)
	}
	if diff := cmp.Diff([]string{"alpha", "beta"}, got); diff != "" {
		t.Errorf("c.Refresh(ctx) mismatch (-want +got):\n%s", diff)
	}
	if lister.calls != 2 {
		t.Errorf("lister.calls after Refresh = %d, want 2", lister.calls)
	}

	// Failed Refresh propagates error without clobbering the cached list.
	wantErr := errors.New("transient gcs error")
	lister.err = wantErr
	if _, err := c.Refresh(t.Context()); !errors.Is(err, wantErr) {
		t.Errorf("c.Refresh(ctx) error = %v, want %v", err, wantErr)
	}
	lister.err = nil
	got, err = c.Projects(t.Context())
	if err != nil {
		t.Fatalf("c.Projects(ctx) after failed Refresh error = %v", err)
	}
	if diff := cmp.Diff([]string{"alpha", "beta"}, got); diff != "" {
		t.Errorf("cached c.Projects(ctx) after failed Refresh mismatch (-want +got):\n%s", diff)
	}

	// Invalidate forces the next Projects call to re-list.
	lister.projects = []string{"alpha", "beta", "gamma"}
	c.Invalidate()
	got, err = c.Projects(t.Context())
	if err != nil {
		t.Fatalf("c.Projects(ctx) after Invalidate error = %v", err)
	}
	if diff := cmp.Diff([]string{"alpha", "beta", "gamma"}, got); diff != "" {
		t.Errorf("c.Projects(ctx) after Invalidate mismatch (-want +got):\n%s", diff)
	}
}

// fakeLister is a projectLister returning canned results and counting calls.
type fakeLister struct {
	projects []string
	err      error
	calls    int
}

func (f *fakeLister) ListProjects(context.Context) ([]string, error) {
	f.calls++
	return f.projects, f.err
}
