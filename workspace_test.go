package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestWorkspaceManager_ClonesThenPullsOnInterval(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := newWorkspaceManager(root, gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Minute)
	now := time.Unix(0, 0)
	m.now = func() time.Time { return now }

	var gotDir string
	do := func() {
		t.Helper()
		if err := m.Do(t.Context(), "proj", func(dir string) error { gotDir = dir; return nil }); err != nil {
			t.Fatalf("Do(%q) error = %v", "proj", err)
		}
	}

	do()
	if want := filepath.Join(root, "proj"); gotDir != want {
		t.Errorf("Do(%q) dir = %q, want %q", "proj", gotDir, want)
	}
	wantInit := [][]string{{"init", "--non-interactive", "--skip-agents", "--remote", "gs://b/proj"}}
	if diff := cmp.Diff(wantInit, runner.callsTo("init")); diff != "" {
		t.Errorf("Do(%q) init calls mismatch (-want +got):\n%s", "proj", diff)
	}

	do() // Within the pull interval: no pull.
	if got := len(runner.callsTo("dolt")); got != 0 {
		t.Errorf("Do(%q) pulls within interval = %d, want 0", "proj", got)
	}

	now = now.Add(time.Minute)
	do()
	if diff := cmp.Diff([][]string{{"dolt", "pull"}}, runner.callsTo("dolt")); diff != "" {
		t.Errorf("Do(%q) pull calls after interval mismatch (-want +got):\n%s", "proj", diff)
	}
	if got := len(runner.callsTo("init")); got != 1 {
		t.Errorf("Do(%q) init calls = %d, want 1", "proj", got)
	}
}

func TestWorkspaceManager_PullFailureIsNotFatal(t *testing.T) {
	runner := &fakeRunner{results: map[string]fakeResult{"dolt": {err: errors.New("network down")}}}
	m := newWorkspaceManager(t.TempDir(), gcsLocation{Bucket: "b"}.ProjectURI, runner, 0)
	for range 2 {
		if err := m.Do(t.Context(), "proj", func(string) error { return nil }); err != nil {
			t.Errorf("Do(%q) with failing pull error = %v, want nil", "proj", err)
		}
	}
}

func TestWorkspaceManager_FailedCloneIsRetried(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{results: map[string]fakeResult{"init": {err: errors.New("clone failed")}}}
	m := newWorkspaceManager(root, gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Minute)

	called := false
	err := m.Do(t.Context(), "proj", func(string) error { called = true; return nil })
	if err == nil {
		t.Fatalf("Do(%q) with failing init error = nil, want error", "proj")
	}
	if called {
		t.Errorf("Do(%q) called fn despite failed init", "proj")
	}
	if _, statErr := os.Stat(filepath.Join(root, "proj")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("os.Stat(%q) after failed Do(%q) error = %v, want not-exist", filepath.Join(root, "proj"), "proj", statErr)
	}

	delete(runner.results, "init")
	if err := m.Do(t.Context(), "proj", func(string) error { return nil }); err != nil {
		t.Errorf("Do(%q) retry error = %v, want nil", "proj", err)
	}
	if got := len(runner.callsTo("init")); got != 2 {
		t.Errorf("Do(%q) retry init calls = %d, want 2", "proj", got)
	}
}
