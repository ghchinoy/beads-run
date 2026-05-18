package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
)

func runBdCmd(args ...string) ([]byte, error) {
	cmd := exec.Command("bd", args...)
	cmd.Stderr = os.Stderr // Pipe errors to the container logs
	return cmd.Output()
}

func listIssuesHandler(w http.ResponseWriter, r *http.Request) {
	out, err := runBdCmd("list", "--json")
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to list issues: %v", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(out)
}

func syncHandler(w http.ResponseWriter, r *http.Request) {
	// Pull latest
	_, err := runBdCmd("dolt", "pull")
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to pull: %v", err), http.StatusInternalServerError)
		return
	}
	
	// Push local changes
	_, err = runBdCmd("dolt", "push")
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to push: %v", err), http.StatusInternalServerError)
		return
	}
	
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"status":"synced"}`))
}

func main() {
	http.HandleFunc("/issues", listIssuesHandler)
	http.HandleFunc("/sync", syncHandler)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("Server listening on port %s", port)
	if err := http.ListenAndServe(":"+port, nil); err != nil {
		log.Fatalf("Server error: %v", err)
	}
}