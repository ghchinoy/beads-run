package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"cloud.google.com/go/storage"
	"google.golang.org/api/iterator"
)

var (
	baseGCSURI = os.Getenv("BASE_GCS_URI")
	workDir    = "/tmp/beads-workspaces"
	mu         sync.Mutex
)

// parseGCSURI returns the bucket name and the prefix.
// e.g., gs://my-bucket/base-folder returns "my-bucket", "base-folder/"
func parseGCSURI(uri string) (string, string, error) {
	if !strings.HasPrefix(uri, "gs://") {
		return "", "", fmt.Errorf("invalid GCS URI, must start with gs://")
	}
	trimmed := strings.TrimPrefix(uri, "gs://")
	parts := strings.SplitN(trimmed, "/", 2)
	bucket := parts[0]
	prefix := ""
	if len(parts) > 1 {
		prefix = parts[1]
		if prefix != "" && !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
	}
	return bucket, prefix, nil
}

// listProjectsHandler lists all subdirectories (projects) under the BASE_GCS_URI.
func listProjectsHandler(w http.ResponseWriter, r *http.Request) {
	if baseGCSURI == "" {
		http.Error(w, "BASE_GCS_URI is not set", http.StatusInternalServerError)
		return
	}

	bucketName, prefix, err := parseGCSURI(baseGCSURI)
	if err != nil {
		http.Error(w, fmt.Sprintf("Configuration error: %v", err), http.StatusInternalServerError)
		return
	}

	ctx := context.Background()
	client, err := storage.NewClient(ctx)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to create storage client: %v", err), http.StatusInternalServerError)
		return
	}
	defer client.Close()

	var projects []string
	it := client.Bucket(bucketName).Objects(ctx, &storage.Query{
		Prefix:    prefix,
		Delimiter: "/",
	})

	for {
		attrs, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			http.Error(w, fmt.Sprintf("Failed to list GCS bucket: %v", err), http.StatusInternalServerError)
			return
		}
		if attrs.Prefix != "" {
			// Extract just the project name from the prefix
			projName := strings.TrimPrefix(attrs.Prefix, prefix)
			projName = strings.TrimSuffix(projName, "/")
			if projName != "" {
				projects = append(projects, projName)
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]interface{}{"projects": projects}); err != nil {
		log.Printf("Failed to encode projects response: %v", err)
	}
}

// ensureWorkspace initializes the local dolt db for a given project if it doesn't exist
func ensureWorkspace(projectID string) (string, error) {
	if baseGCSURI == "" {
		return "", fmt.Errorf("BASE_GCS_URI is not set")
	}

	projectPath := filepath.Join(workDir, projectID)
	beadsPath := filepath.Join(projectPath, ".beads")

	mu.Lock()
	defer mu.Unlock()

	if _, err := os.Stat(beadsPath); !os.IsNotExist(err) {
		// Already initialized. Pull to be safe
		_, err := runBdCmd(projectPath, "dolt", "pull")
		if err != nil {
			log.Printf("Failed to pull latest for %s: %v. Continuing with current state.", projectID, err)
		}
		return projectPath, nil
	}

	// Make dir
	if err := os.MkdirAll(projectPath, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory %s: %w", projectPath, err)
	}

	// Init beads (skip-agents, non-interactive)
	_, err := runBdCmd(projectPath, "init", "--skip-agents", "--non-interactive")
	if err != nil {
		return "", fmt.Errorf("failed to initialize beads for %s: %w", projectID, err)
	}

	remoteURI := strings.TrimSuffix(baseGCSURI, "/") + "/" + projectID
	
	// Config remote
	_, err = runBdCmd(projectPath, "config", "set", "federation.remote", remoteURI)
	if err != nil {
		return "", fmt.Errorf("failed to set federation remote for %s: %w", projectID, err)
	}

	// Pull from GCS
	_, err = runBdCmd(projectPath, "dolt", "pull")
	if err != nil {
		log.Printf("Failed to pull from %s (might be empty): %v", remoteURI, err)
	}

	return projectPath, nil
}

func runBdCmd(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("bd", args...)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr // Pipe errors to the container logs
	return cmd.Output()
}

func listIssuesHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("project_id")
	if projectID == "" {
		http.Error(w, "project_id is required", http.StatusBadRequest)
		return
	}

	dir, err := ensureWorkspace(projectID)
	if err != nil {
		http.Error(w, fmt.Sprintf("Workspace error: %v", err), http.StatusInternalServerError)
		return
	}

	out, err := runBdCmd(dir, "list", "--status", "open,in_progress,blocked,deferred", "--tree", "--json")
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to list issues: %v", err), http.StatusInternalServerError)
		return
	}
	
	w.Header().Set("Content-Type", "application/json")
	w.Write(out)
}

func listAllIssuesHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("project_id")
	if projectID == "" {
		http.Error(w, "project_id is required", http.StatusBadRequest)
		return
	}

	dir, err := ensureWorkspace(projectID)
	if err != nil {
		http.Error(w, fmt.Sprintf("Workspace error: %v", err), http.StatusInternalServerError)
		return
	}

	out, err := runBdCmd(dir, "list", "--all", "--tree", "--json")
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to list all issues: %v", err), http.StatusInternalServerError)
		return
	}
	
	w.Header().Set("Content-Type", "application/json")
	w.Write(out)
}

func getIssueHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("project_id")
	issueID := r.PathValue("issue_id")

	if projectID == "" || issueID == "" {
		http.Error(w, "project_id and issue_id are required", http.StatusBadRequest)
		return
	}

	dir, err := ensureWorkspace(projectID)
	if err != nil {
		http.Error(w, fmt.Sprintf("Workspace error: %v", err), http.StatusInternalServerError)
		return
	}

	out, err := runBdCmd(dir, "show", issueID, "--json")
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to get issue: %v", err), http.StatusInternalServerError)
		return
	}
	
	w.Header().Set("Content-Type", "application/json")
	w.Write(out)
}

func syncHandler(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("project_id")
	if projectID == "" {
		http.Error(w, "project_id is required", http.StatusBadRequest)
		return
	}

	dir, err := ensureWorkspace(projectID)
	if err != nil {
		http.Error(w, fmt.Sprintf("Workspace error: %v", err), http.StatusInternalServerError)
		return
	}

	// ensureWorkspace already pulls. We can just push local changes if any.
	_, err = runBdCmd(dir, "dolt", "push")
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to push: %v", err), http.StatusInternalServerError)
		return
	}
	
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"status":"synced"}`))
}

func main() {
	if baseGCSURI == "" {
		log.Println("WARNING: BASE_GCS_URI is not set. Workspace initialization will fail.")
	} else {
		log.Printf("Using BASE_GCS_URI: %s", baseGCSURI)
	}

	mux := http.NewServeMux()
	
	mux.HandleFunc("GET /projects", listProjectsHandler)
	mux.HandleFunc("GET /projects/{project_id}/issues", listIssuesHandler)
	mux.HandleFunc("GET /projects/{project_id}/issues/all", listAllIssuesHandler)
	mux.HandleFunc("GET /projects/{project_id}/issues/{issue_id}", getIssueHandler)
	mux.HandleFunc("POST /projects/{project_id}/sync", syncHandler)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("Server listening on port %s", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatalf("Server error: %v", err)
	}
}
