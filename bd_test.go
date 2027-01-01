package main

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestBdError_Error(t *testing.T) {
	exitErr := errors.New("exit status 1")
	tests := []struct {
		name string
		err  *bdError
		want string
	}{
		{
			name: "exit_error_only",
			err: &bdError{
				Args: []string{"sql", "--json", "-q", "SELECT 1;"},
				Err:  exitErr,
			},
			want: "bd sql --json -q SELECT 1;: exit status 1",
		},
		{
			name: "stderr_only",
			err: &bdError{
				Args:   []string{"list", "--json"},
				Stderr: "database unreachable",
				Err:    exitErr,
			},
			want: "bd list --json: exit status 1: database unreachable",
		},
		{
			name: "envelope_error_with_empty_stderr",
			err: &bdError{
				Args:   []string{"sql", "--json", "-q", "SELECT * FROM issues AS OF 'deadbeef';"},
				Stdout: []byte(`{"data":{"error":"query error: Error 1105 (HY000): target commit not found"},"schema_version":1}`),
				Err:    exitErr,
			},
			want: "bd sql --json -q SELECT * FROM issues AS OF 'deadbeef';: exit status 1: query error: Error 1105 (HY000): target commit not found",
		},
		{
			name: "stderr_warning_plus_envelope_error",
			err: &bdError{
				Args:   []string{"sql", "--json", "-q", "SELECT 1;"},
				Stderr: "Warning: dolt_server_port in metadata.json is deprecated",
				Stdout: []byte(`{"data":{"error":"query error: Error 1105 (HY000): branch not found: remotes/origin/main"}}`),
				Err:    exitErr,
			},
			want: "bd sql --json -q SELECT 1;: exit status 1: Warning: dolt_server_port in metadata.json is deprecated: query error: Error 1105 (HY000): branch not found: remotes/origin/main",
		},
		{
			name: "envelope_error_already_in_stderr_not_duplicated",
			err: &bdError{
				Args:   []string{"sql", "--json"},
				Stderr: "query error: Error 1105 (HY000): target commit not found",
				Stdout: []byte(`{"data":{"error":"query error: Error 1105 (HY000): target commit not found"}}`),
				Err:    exitErr,
			},
			want: "bd sql --json: exit status 1: query error: Error 1105 (HY000): target commit not found",
		},
		{
			name: "malformed_stdout_json_ignored",
			err: &bdError{
				Args:   []string{"sql", "--json"},
				Stdout: []byte("not json"),
				Err:    exitErr,
			},
			want: "bd sql --json: exit status 1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.err.Error()
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("(*bdError).Error() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestClassifyBdSchemaError(t *testing.T) {
	exitErr := errors.New("exit status 1")
	tests := []struct {
		name            string
		err             error
		wantOK          bool
		wantStatus      int
		wantCode        string
		wantRemediation string
	}{
		{
			name:   "nil_error",
			err:    nil,
			wantOK: false,
		},
		{
			name: "generic_bd_error",
			err: &bdError{
				Args:   []string{"list", "--json"},
				Stderr: "dial tcp 127.0.0.1:3307: connection refused",
				Err:    exitErr,
			},
			wantOK: false,
		},
		{
			name: "migration_required_in_stderr",
			err: &bdError{
				Args:   []string{"init", "--remote", "gs://secret-bucket/proj"},
				Stderr: "Error: refusing to auto-apply 3 pending schema migrations on remote-backed database /tmp/ws/proj",
				Err:    exitErr,
			},
			wantOK:     true,
			wantStatus: http.StatusConflict,
			wantCode:   errCodeSchemaMigrationRequired,
		},
		{
			name: "migration_required_in_envelope_error",
			err: &bdError{
				Args:   []string{"list", "--json"},
				Stdout: []byte(`{"data":{"error":"database has 2 pending schema migrations; run bd migrate --force"}}`),
				Err:    exitErr,
			},
			wantOK:     true,
			wantStatus: http.StatusConflict,
			wantCode:   errCodeSchemaMigrationRequired,
		},
		{
			name: "migration_required_wrapped_error",
			err: fmt.Errorf("cloning %q from gs://secret-bucket/proj: %w", "proj", &bdError{
				Args:   []string{"init"},
				Stderr: "REFUSING TO AUTO-APPLY pending schema migration",
				Err:    exitErr,
			}),
			wantOK:          true,
			wantStatus:      http.StatusConflict,
			wantCode:        errCodeSchemaMigrationRequired,
			wantRemediation: "bd migrate schema --force && bd dolt push",
		},
		{
			name: "migration_required_v1_5_refusal_in_stderr",
			err: &bdError{
				Args:   []string{"init", "--remote", "gs://secret-bucket/knot-discover"},
				Stderr: "Error: database needs 9 schema migrations (v66 -> v75); bd will not migrate it automatically",
				Err:    exitErr,
			},
			wantOK:          true,
			wantStatus:      http.StatusConflict,
			wantCode:        errCodeSchemaMigrationRequired,
			wantRemediation: "bd migrate schema --force && bd dolt push",
		},
		{
			name: "migration_required_v1_5_needs_singular",
			err: &bdError{
				Args:   []string{"init", "--remote", "gs://secret-bucket/beads-run"},
				Stdout: []byte(`{"data":{"error":"needs 1 schema migration (v74 -> v75)"}}`),
				Err:    exitErr,
			},
			wantOK:          true,
			wantStatus:      http.StatusConflict,
			wantCode:        errCodeSchemaMigrationRequired,
			wantRemediation: "bd migrate schema --force && bd dolt push",
		},
		{
			name: "schema_migration_generic_failure_not_misclassified",
			err: &bdError{
				Args:   []string{"init", "--remote", "gs://secret-bucket/proj"},
				Stderr: "schema migration failed: disk full",
				Err:    exitErr,
			},
			wantOK: false,
		},
		{
			name: "version_mismatch_table_has_unknown_fields",
			err: &bdError{
				Args:   []string{"list", "--json"},
				Stderr: "Error 1105 (HY000): table has unknown fields",
				Err:    exitErr,
			},
			wantOK:     true,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   errCodeSchemaVersionMismatch,
		},
		{
			name: "version_mismatch_does_not_have_column_in_envelope",
			err: &bdError{
				Args:   []string{"show", "--json", "--", "proj-1"},
				Stdout: []byte(`{"data":{"error":"Error 1105: table issues does not have column 'foo'"}}`),
				Err:    exitErr,
			},
			wantOK:     true,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   errCodeSchemaVersionMismatch,
		},
		{
			name: "version_mismatch_schema_skew",
			err: &bdError{
				Args:   []string{"list", "--json"},
				Stderr: "schema skew detected: client behind remote database",
				Err:    exitErr,
			},
			wantOK:     true,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   errCodeSchemaVersionMismatch,
		},
		{
			name:       "version_mismatch_database_is_newer",
			err:        errors.New("database is newer than this version of bd"),
			wantOK:     true,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   errCodeSchemaVersionMismatch,
		},
		{
			name: "version_mismatch_schema_version",
			err: &bdError{
				Args:   []string{"status", "--json"},
				Stderr: "unsupported schema version 72",
				Err:    exitErr,
			},
			wantOK:     true,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   errCodeSchemaVersionMismatch,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := classifyBdSchemaError(tc.err)
			if ok != tc.wantOK {
				t.Fatalf("classifyBdSchemaError(%v) ok = %v, want %v", tc.err, ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got.Status != tc.wantStatus {
				t.Errorf("classifyBdSchemaError(%v) Status = %d, want %d", tc.err, got.Status, tc.wantStatus)
			}
			if got.Code != tc.wantCode {
				t.Errorf("classifyBdSchemaError(%v) Code = %q, want %q", tc.err, got.Code, tc.wantCode)
			}
			if got.Error == "" || got.Hint == "" || got.Remediation == "" {
				t.Errorf("classifyBdSchemaError(%v) = %+v, want non-empty Error, Hint, and Remediation", tc.err, got)
			}
			if tc.wantRemediation != "" && got.Remediation != tc.wantRemediation {
				t.Errorf("classifyBdSchemaError(%v) Remediation = %q, want %q", tc.err, got.Remediation, tc.wantRemediation)
			}
		})
	}
}
