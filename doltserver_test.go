package main

import (
	"strings"
	"testing"
)

func TestDoltDatabaseName(t *testing.T) {
	tests := []struct {
		name       string
		projectID  string
		generation int
		wantPrefix string
		wantSuffix string
	}{
		{
			name:       "hyphenated project",
			projectID:  "knot-discover",
			generation: 1,
			wantPrefix: "beads_knot_discover_",
			wantSuffix: "_g1",
		},
		{
			name:       "reclone increments generation",
			projectID:  "knot-discover",
			generation: 2,
			wantPrefix: "beads_knot_discover_",
			wantSuffix: "_g2",
		},
		{
			name:       "leading digits and dots",
			projectID:  "123.app.v2",
			generation: 0,
			wantPrefix: "beads_123_app_v2_",
			wantSuffix: "_g1",
		},
		{
			name:       "long project truncated below mysql 64 char limit",
			projectID:  strings.Repeat("a", 100),
			generation: 1,
			wantPrefix: "beads_" + strings.Repeat("a", 32) + "_",
			wantSuffix: "_g1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := doltDatabaseName(tc.projectID, tc.generation)
			if !strings.HasPrefix(got, tc.wantPrefix) {
				t.Errorf("doltDatabaseName(%q, %d) = %q, want prefix %q", tc.projectID, tc.generation, got, tc.wantPrefix)
			}
			if !strings.HasSuffix(got, tc.wantSuffix) {
				t.Errorf("doltDatabaseName(%q, %d) = %q, want suffix %q", tc.projectID, tc.generation, got, tc.wantSuffix)
			}
			if len(got) > 64 {
				t.Errorf("doltDatabaseName(%q, %d) length = %d, want <= 64 (%q)", tc.projectID, tc.generation, len(got), got)
			}
		})
	}

	// Distinct project IDs with identical normalized slugs must not collide.
	a := doltDatabaseName("foo-bar", 1)
	b := doltDatabaseName("foo_bar", 1)
	if a == b {
		t.Errorf("doltDatabaseName(%q, 1) == doltDatabaseName(%q, 1) = %q, want distinct names", "foo-bar", "foo_bar", a)
	}
}

func TestValidDoltDatabaseName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "generated_name", in: doltDatabaseName("decision-lab", 1), want: true},
		{name: "simple_alnum", in: "beads_test_1", want: true},
		{name: "empty", in: "", want: false},
		{name: "too_long", in: strings.Repeat("a", 65), want: false},
		{name: "backtick_rejected", in: "beads`; DROP TABLE issues;--", want: false},
		{name: "hyphen_rejected", in: "decision-lab", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := validDoltDatabaseName(tc.in); got != tc.want {
				t.Errorf("validDoltDatabaseName(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestDoltServerEndpoint_DropDatabaseValidation(t *testing.T) {
	var nilEndpoint *doltServerEndpoint
	if err := nilEndpoint.DropDatabase(t.Context(), "beads_proj_1"); err != nil {
		t.Errorf("nilEndpoint.DropDatabase() error = %v, want nil", err)
	}

	ep := &doltServerEndpoint{host: "127.0.0.1", port: 33070}
	if err := ep.DropDatabase(t.Context(), "bad`name"); err == nil {
		t.Errorf("ep.DropDatabase(invalid) error = nil, want error")
	}
}

func TestConfigFromEnv_DoltSettings(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		wantMode string
		wantHost string
		wantPort int
		wantErr  bool
	}{
		{
			name:     "defaults to server mode with ephemeral port",
			env:      map[string]string{"BASE_GCS_URI": "gs://bucket/prefix"},
			wantMode: doltModeServer,
			wantHost: "",
			wantPort: 0,
		},
		{
			name: "embedded mode allowed",
			env: map[string]string{
				"BASE_GCS_URI": "gs://bucket/prefix",
				"DOLT_MODE":    "embedded",
			},
			wantMode: doltModeEmbedded,
		},
		{
			name: "external server host and port",
			env: map[string]string{
				"BASE_GCS_URI":     "gs://bucket/prefix",
				"DOLT_MODE":        "server",
				"DOLT_SERVER_HOST": "127.0.0.1",
				"DOLT_SERVER_PORT": "3307",
			},
			wantMode: doltModeServer,
			wantHost: "127.0.0.1",
			wantPort: 3307,
		},
		{
			name: "invalid dolt mode rejected",
			env: map[string]string{
				"BASE_GCS_URI": "gs://bucket/prefix",
				"DOLT_MODE":    "mysql",
			},
			wantErr: true,
		},
		{
			name: "invalid dolt port rejected",
			env: map[string]string{
				"BASE_GCS_URI":     "gs://bucket/prefix",
				"DOLT_SERVER_PORT": "not-a-port",
			},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BASE_GCS_URI", "")
			t.Setenv("DOLT_MODE", "")
			t.Setenv("DOLT_SERVER_HOST", "")
			t.Setenv("DOLT_SERVER_PORT", "")
			t.Setenv("GITHUB_REPOS", "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg, err := configFromEnv()
			if tc.wantErr {
				if err == nil {
					t.Errorf("configFromEnv(%v) succeeded with %+v, want error", tc.env, cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("configFromEnv(%v) error = %v", tc.env, err)
			}
			if cfg.doltMode != tc.wantMode || cfg.doltServerHost != tc.wantHost || cfg.doltServerPort != tc.wantPort {
				t.Errorf("configFromEnv(%v) = (mode=%q, host=%q, port=%d), want (%q, %q, %d)",
					tc.env, cfg.doltMode, cfg.doltServerHost, cfg.doltServerPort, tc.wantMode, tc.wantHost, tc.wantPort)
			}
		})
	}
}
