package main

import (
	"errors"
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
