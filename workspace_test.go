package main

import (
	"context"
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

func TestWorkspaceManager_SkipsPullWhenRevisionUnchanged(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := newWorkspaceManager(root, gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Minute)
	now := time.Unix(0, 0)
	m.now = func() time.Time { return now }

	rev := "1001"
	m.remoteRevision = func(context.Context, string) (string, error) { return rev, nil }

	do := func() {
		t.Helper()
		if err := m.Do(t.Context(), "proj", func(string) error { return nil }); err != nil {
			t.Fatalf("Do(%q) error = %v", "proj", err)
		}
	}

	do() // Cold clone captures rev=1001.
	now = now.Add(time.Minute)
	do() // Revision unchanged: pull should be skipped.
	if got := len(runner.callsTo("dolt")); got != 0 {
		t.Errorf("Do(%q) pulls with unchanged revision = %d, want 0", "proj", got)
	}

	rev = "1002"
	now = now.Add(time.Minute)
	do() // Revision changed: pull should run.
	if got := len(runner.callsTo("dolt")); got != 1 {
		t.Errorf("Do(%q) pulls after revision change = %d, want 1", "proj", got)
	}

	now = now.Add(time.Minute)
	do() // Revision still 1002: pull skipped again.
	if got := len(runner.callsTo("dolt")); got != 1 {
		t.Errorf("Do(%q) pulls after steady revision = %d, want 1", "proj", got)
	}
}

func TestWorkspaceManager_ReclonesOnStompedMerge(t *testing.T) {
	root := t.TempDir()
	stompedErr := &bdError{
		Args:     []string{"dolt", "pull"},
		ExitCode: 1,
		Stderr:   "Error: merge origin/main: Error 1105: error: local changes would be stomped by merge:\n\tevents\n Please commit your changes before you merge.",
		Err:      errors.New("exit status 1"),
	}
	runner := &fakeRunner{results: map[string]fakeResult{"dolt": {err: stompedErr}}}
	m := newWorkspaceManager(root, gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Minute)
	now := time.Unix(0, 0)
	m.now = func() time.Time { return now }

	rev := "2001"
	m.remoteRevision = func(context.Context, string) (string, error) { return rev, nil }

	do := func() {
		t.Helper()
		if err := m.Do(t.Context(), "proj", func(dir string) error {
			if _, err := os.Stat(filepath.Join(dir, ".beads")); err != nil {
				t.Errorf("workspace .beads missing: %v", err)
			}
			return nil
		}); err != nil {
			t.Fatalf("Do(%q) error = %v", "proj", err)
		}
	}

	do() // Cold clone at rev=2001.
	rev = "2002"
	now = now.Add(time.Minute)
	do() // Pull hits stomped-merge error -> triggers clean staging re-clone.

	if got := len(runner.callsTo("dolt")); got != 1 {
		t.Errorf("Do(%q) pull calls = %d, want 1", "proj", got)
	}
	if got := len(runner.callsTo("init")); got != 2 {
		t.Errorf("Do(%q) init calls after stomped reclone = %d, want 2", "proj", got)
	}
	if !m.HasSchemaDrift("proj") {
		t.Errorf("HasSchemaDrift(%q) = false, want true after stomped reclone", "proj")
	}
	if _, err := os.Stat(filepath.Join(root, "proj.reclone")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staging dir proj.reclone still exists: %v", err)
	}

	now = now.Add(time.Minute)
	do() // Revision still 2002: no further pull or re-clone.
	if got := len(runner.callsTo("dolt")); got != 1 {
		t.Errorf("Do(%q) pull calls after recovery = %d, want 1", "proj", got)
	}
	if got := len(runner.callsTo("init")); got != 2 {
		t.Errorf("Do(%q) init calls after recovery = %d, want 2", "proj", got)
	}
	if !m.HasSchemaDrift("proj") {
		t.Errorf("HasSchemaDrift(%q) = false while revision unchanged, want true", "proj")
	}

	// Once the remote is migrated and a normal pull succeeds, schemaDrift clears.
	delete(runner.results, "dolt")
	rev = "2003"
	now = now.Add(time.Minute)
	do()
	if m.HasSchemaDrift("proj") {
		t.Errorf("HasSchemaDrift(%q) = true after clean pull, want false", "proj")
	}
}

func TestWorkspaceManager_FailedReclonePreservesCache(t *testing.T) {
	root := t.TempDir()
	stompedErr := &bdError{
		Args:     []string{"dolt", "pull"},
		ExitCode: 1,
		Stderr:   "Error 1105: error: local changes would be stomped by merge:\n\tevents",
		Err:      errors.New("exit status 1"),
	}
	runner := &fakeRunner{}
	m := newWorkspaceManager(root, gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Minute)
	now := time.Unix(0, 0)
	m.now = func() time.Time { return now }

	if err := m.Do(t.Context(), "proj", func(string) error { return nil }); err != nil {
		t.Fatalf("initial Do(%q) error = %v", "proj", err)
	}
	marker := filepath.Join(root, "proj", ".beads", "marker")
	if err := os.WriteFile(marker, []byte("cached"), 0o644); err != nil {
		t.Fatalf("writing marker: %v", err)
	}

	runner.results = map[string]fakeResult{
		"dolt": {err: stompedErr},
		"init": {err: errors.New("gcs temporarily unavailable")},
	}
	now = now.Add(time.Minute)
	if err := m.Do(t.Context(), "proj", func(dir string) error {
		got, err := os.ReadFile(filepath.Join(dir, ".beads", "marker"))
		if err != nil {
			t.Fatalf("reading preserved cache marker: %v", err)
		}
		if string(got) != "cached" {
			t.Errorf("marker = %q, want %q", got, "cached")
		}
		return nil
	}); err != nil {
		t.Fatalf("Do(%q) with failed reclone error = %v, want nil", "proj", err)
	}
	if _, err := os.Stat(filepath.Join(root, "proj.reclone")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("failed staging dir proj.reclone not cleaned up: %v", err)
	}
}

func TestWorkspaceManager_ServerModeInitAndReclone(t *testing.T) {
	root := t.TempDir()
	stompedErr := &bdError{
		Args:     []string{"dolt", "pull"},
		ExitCode: 1,
		Stderr:   "Error 1105: error: local changes would be stomped by merge:\n\tevents",
		Err:      errors.New("exit status 1"),
	}
	runner := &fakeRunner{results: map[string]fakeResult{"dolt": {err: stompedErr}}}
	m := newWorkspaceManager(root, gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Minute)
	m.doltServer = &doltServerEndpoint{host: "127.0.0.1", port: 33070}
	now := time.Unix(0, 0)
	m.now = func() time.Time { return now }

	rev := "1"
	m.remoteRevision = func(context.Context, string) (string, error) { return rev, nil }

	if err := m.Do(t.Context(), "knot-discover", func(string) error { return nil }); err != nil {
		t.Fatalf("initial Do(%q) error = %v", "knot-discover", err)
	}

	rev = "2"
	now = now.Add(time.Minute)
	if err := m.Do(t.Context(), "knot-discover", func(string) error { return nil }); err != nil {
		t.Fatalf("reclone Do(%q) error = %v", "knot-discover", err)
	}

	dbGen1 := doltDatabaseName("knot-discover", 1)
	dbGen2 := doltDatabaseName("knot-discover", 2)
	wantInits := [][]string{
		{
			"init", "--non-interactive", "--skip-agents", "--skip-hooks",
			"--server", "--external",
			"--server-host", "127.0.0.1",
			"--server-port", "33070",
			"--database", dbGen1,
			"--remote", "gs://b/knot-discover",
		},
		{
			"init", "--non-interactive", "--skip-agents", "--skip-hooks",
			"--server", "--external",
			"--server-host", "127.0.0.1",
			"--server-port", "33070",
			"--database", dbGen2,
			"--remote", "gs://b/knot-discover",
		},
	}
	if diff := cmp.Diff(wantInits, runner.callsTo("init")); diff != "" {
		t.Errorf("server-mode init calls mismatch (-want +got):\n%s", diff)
	}

	wantSQL := [][]string{
		{"sql", "-q", "DROP DATABASE IF EXISTS `" + dbGen1 + "`;"},
	}
	if diff := cmp.Diff(wantSQL, runner.callsTo("sql")); diff != "" {
		t.Errorf("server-mode drop database calls mismatch (-want +got):\n%s", diff)
	}
}

type funcRunner struct {
	fn func(ctx context.Context, dir string, args ...string) ([]byte, error)
}

func (f funcRunner) Run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return f.fn(ctx, dir, args...)
}

func TestWorkspaceManager_ServerModeFailedCloneDropsOrphanedDB(t *testing.T) {
	root := t.TempDir()
	schemaErr := &bdError{
		Args:     []string{"init"},
		ExitCode: 1,
		Stderr:   "The database cloned from gs://b/decision-lab needs 9 schema migrations (v66 -> v75).\n  bd will not migrate it automatically",
		Err:      errors.New("exit status 1"),
	}
	migrated := false
	existingDBs := map[string]bool{}
	var initDBs []string
	var droppedDBs []string

	runner := funcRunner{fn: func(_ context.Context, dir string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "init" {
			var db string
			for i := 0; i < len(args)-1; i++ {
				if args[i] == "--database" {
					db = args[i+1]
				}
			}
			initDBs = append(initDBs, db)
			if existingDBs[db] {
				return nil, &bdError{
					Args:     args,
					ExitCode: 1,
					Stderr:   "Error 1007 (HY000): can't create database " + db + "; database exists",
					Err:      errors.New("exit status 1"),
				}
			}
			// Simulate bd init cloning the DB onto dolt sql-server before checking schema.
			existingDBs[db] = true
			if !migrated {
				return nil, schemaErr
			}
			if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
				return nil, err
			}
			return nil, nil
		}
		return nil, nil
	}}

	m := newWorkspaceManager(root, gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Minute)
	m.doltServer = &doltServerEndpoint{host: "127.0.0.1", port: 33070}
	m.dropDatabase = func(_ context.Context, dbName string) error {
		droppedDBs = append(droppedDBs, dbName)
		delete(existingDBs, dbName)
		return nil
	}

	// Two consecutive requests against an unmigrated remote must both report
	// the schema migration error (not Error 1007) and clean up the orphaned DB.
	for attempt := range 2 {
		err := m.Do(t.Context(), "decision-lab", func(string) error { return nil })
		info, ok := classifyBdSchemaError(err)
		if !ok || info.Code != errCodeSchemaMigrationRequired {
			t.Fatalf("attempt %d: Do() error = %v, want schema_migration_required", attempt+1, err)
		}
	}

	// Once the remote is migrated, the next request clones cleanly.
	migrated = true
	if err := m.Do(t.Context(), "decision-lab", func(string) error { return nil }); err != nil {
		t.Fatalf("Do() after migration error = %v, want nil", err)
	}

	dbGen1 := doltDatabaseName("decision-lab", 1)
	if diff := cmp.Diff([]string{dbGen1, dbGen1, dbGen1}, initDBs); diff != "" {
		t.Errorf("init database names mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{dbGen1, dbGen1}, droppedDBs); diff != "" {
		t.Errorf("dropped database names mismatch (-want +got):\n%s", diff)
	}
}

func TestWorkspaceManager_ServerModeFailedDropAdvancesGeneration(t *testing.T) {
	root := t.TempDir()
	existingDBs := map[string]bool{}
	var initDBs []string
	failFirst := true

	runner := funcRunner{fn: func(_ context.Context, dir string, args ...string) ([]byte, error) {
		var db string
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--database" {
				db = args[i+1]
			}
		}
		initDBs = append(initDBs, db)
		if existingDBs[db] {
			return nil, &bdError{
				Args:     args,
				ExitCode: 1,
				Stderr:   "Error 1007 (HY000): can't create database " + db + "; database exists",
				Err:      errors.New("exit status 1"),
			}
		}
		existingDBs[db] = true
		if failFirst {
			failFirst = false
			return nil, errors.New("needs 9 schema migrations (v66 -> v75)")
		}
		return nil, os.MkdirAll(filepath.Join(dir, ".beads"), 0o755)
	}}

	m := newWorkspaceManager(root, gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Minute)
	m.doltServer = &doltServerEndpoint{host: "127.0.0.1", port: 33070}
	m.dropDatabase = func(_ context.Context, _ string) error {
		return errors.New("dolt sql temporarily unavailable")
	}

	if err := m.Do(t.Context(), "decision-lab", func(string) error { return nil }); err == nil {
		t.Fatalf("first Do() error = nil, want error")
	}
	if err := m.Do(t.Context(), "decision-lab", func(string) error { return nil }); err != nil {
		t.Fatalf("second Do() error = %v, want nil (advanced generation avoids Error 1007)", err)
	}

	wantDBs := []string{
		doltDatabaseName("decision-lab", 1),
		doltDatabaseName("decision-lab", 2),
	}
	if diff := cmp.Diff(wantDBs, initDBs); diff != "" {
		t.Errorf("init database names mismatch (-want +got):\n%s", diff)
	}
}

func TestWorkspaceManager_ServerModeHealsExistingDatabaseOnInit(t *testing.T) {
	root := t.TempDir()
	dbGen1 := doltDatabaseName("decision-lab", 1)
	existingDBs := map[string]bool{dbGen1: true}
	var droppedDBs []string
	initCalls := 0

	runner := funcRunner{fn: func(_ context.Context, dir string, args ...string) ([]byte, error) {
		initCalls++
		var db string
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--database" {
				db = args[i+1]
			}
		}
		if existingDBs[db] {
			return nil, &bdError{
				Args:     args,
				ExitCode: 1,
				Stderr:   "Error 1007 (HY000): can't create database " + db + "; database exists",
				Err:      errors.New("exit status 1"),
			}
		}
		existingDBs[db] = true
		return nil, os.MkdirAll(filepath.Join(dir, ".beads"), 0o755)
	}}

	m := newWorkspaceManager(root, gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Minute)
	m.doltServer = &doltServerEndpoint{host: "127.0.0.1", port: 33070}
	m.dropDatabase = func(_ context.Context, dbName string) error {
		droppedDBs = append(droppedDBs, dbName)
		delete(existingDBs, dbName)
		return nil
	}

	if err := m.Do(t.Context(), "decision-lab", func(string) error { return nil }); err != nil {
		t.Fatalf("Do() error = %v, want nil after self-healing stale database", err)
	}
	if initCalls != 2 {
		t.Errorf("init calls = %d, want 2 (initial collision + retry after drop)", initCalls)
	}
	if diff := cmp.Diff([]string{dbGen1}, droppedDBs); diff != "" {
		t.Errorf("dropped databases mismatch (-want +got):\n%s", diff)
	}
}

func TestWorkspaceManager_Refresh(t *testing.T) {
	tests := []struct {
		name         string
		initialRev   string
		nextRev      string
		useRevCheck  bool
		pullErr      error
		wantUpdated  bool
		wantPullCall int
	}{
		{
			name:         "skips_pull_when_revision_unchanged",
			initialRev:   "rev-1",
			nextRev:      "rev-1",
			useRevCheck:  true,
			wantUpdated:  false,
			wantPullCall: 0,
		},
		{
			name:         "pulls_within_interval_when_revision_changed",
			initialRev:   "rev-1",
			nextRev:      "rev-2",
			useRevCheck:  true,
			wantUpdated:  true,
			wantPullCall: 1,
		},
		{
			name:         "returns_false_when_pull_fails",
			initialRev:   "rev-1",
			nextRev:      "rev-2",
			useRevCheck:  true,
			pullErr:      errors.New("gcs unavailable"),
			wantUpdated:  false,
			wantPullCall: 1,
		},
		{
			name:         "pulls_when_revision_check_unconfigured",
			useRevCheck:  false,
			wantUpdated:  true,
			wantPullCall: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{results: map[string]fakeResult{}}
			if tc.pullErr != nil {
				runner.results["dolt"] = fakeResult{err: tc.pullErr}
			}
			m := newWorkspaceManager(t.TempDir(), gcsLocation{Bucket: "b"}.ProjectURI, runner, time.Hour)
			now := time.Unix(0, 0)
			m.now = func() time.Time { return now }

			rev := tc.initialRev
			if tc.useRevCheck {
				m.remoteRevision = func(context.Context, string) (string, error) { return rev, nil }
			}

			if err := m.Do(t.Context(), "proj", func(string) error { return nil }); err != nil {
				t.Fatalf("initial Do(%q) error = %v", "proj", err)
			}

			rev = tc.nextRev
			gotUpdated, err := m.Refresh(t.Context(), "proj")
			if err != nil {
				t.Fatalf("Refresh(%q) error = %v", "proj", err)
			}
			if gotUpdated != tc.wantUpdated {
				t.Errorf("Refresh(%q) updated = %v, want %v", "proj", gotUpdated, tc.wantUpdated)
			}
			if gotPulls := len(runner.callsTo("dolt")); gotPulls != tc.wantPullCall {
				t.Errorf("Refresh(%q) pull calls = %d, want %d", "proj", gotPulls, tc.wantPullCall)
			}
		})
	}
}
