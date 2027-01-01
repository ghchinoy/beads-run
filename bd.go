package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var semverPattern = regexp.MustCompile(`v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)`)

const toolVersionTimeout = 5 * time.Second

// parseToolVersion extracts the first semantic version from CLI version output
// (such as `bd version` or `dolt version`) and normalizes it with a leading "v".
func parseToolVersion(raw string) string {
	m := semverPattern.FindStringSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	return "v" + m[1]
}

// detectToolVersion runs `binary args...` with a short timeout and parses its
// semantic version. It returns "" if the binary is unavailable or fails.
func detectToolVersion(ctx context.Context, binary string, args ...string) string {
	probeCtx, cancel := context.WithTimeout(ctx, toolVersionTimeout)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, binary, args...).Output()
	if err != nil {
		return ""
	}
	return parseToolVersion(string(out))
}

// resolveRuntimeVersion prefers a detected runtime version and falls back to
// the build-time ldflags version, normalizing either to a "v"-prefixed semver
// when possible.
func resolveRuntimeVersion(detected, fallback string) string {
	if v := normalizeVersion(detected); v != "" {
		return v
	}
	return normalizeVersion(fallback)
}

func normalizeVersion(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if v := parseToolVersion(raw); v != "" {
		return v
	}
	return raw
}

// bdRunner runs the bd CLI in a workspace directory and returns its stdout.
type bdRunner interface {
	Run(ctx context.Context, dir string, args ...string) ([]byte, error)
}

// execRunner runs the real bd binary as a subprocess.
type execRunner struct {
	// binary is the bd executable; "bd" resolves it via $PATH.
	binary string
	// timeout bounds every invocation; zero means no extra deadline.
	timeout time.Duration
	// extraEnv appends additional KEY=VALUE environment overrides for bd.
	extraEnv []string
}

// Run executes bd with args in dir. JSON output is wrapped in bd's standard
// envelope ({"data": ..., "schema_version": N}). A non-zero exit is reported
// as a *bdError carrying stdout and stderr for diagnosis.
func (r execRunner) Run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if r.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, r.binary, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"BD_JSON_ENVELOPE=1",
		"BD_NON_INTERACTIVE=1",
		"BD_NO_PERSONAL_REMOTES=1",
	)
	cmd.Env = append(cmd.Env, r.extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), nil
	}
	exitCode := -1
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		exitCode = exitErr.ExitCode()
	}
	return stdout.Bytes(), &bdError{
		Args:     args,
		ExitCode: exitCode,
		Stdout:   stdout.Bytes(),
		Stderr:   strings.TrimSpace(stderr.String()),
		Err:      err,
	}
}

// bdError describes a failed bd invocation.
type bdError struct {
	Args     []string
	ExitCode int
	Stdout   []byte
	Stderr   string
	Err      error
}

func (e *bdError) Error() string {
	msg := fmt.Sprintf("bd %s: %v", strings.Join(e.Args, " "), e.Err)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	if envErr := strings.TrimSpace(e.EnvelopeError()); envErr != "" && !strings.Contains(e.Stderr, envErr) {
		msg += ": " + envErr
	}
	return msg
}

func (e *bdError) Unwrap() error { return e.Err }

// EnvelopeError returns the "data.error" message bd writes to stdout in JSON
// mode when a command fails, or "" if there is none.
func (e *bdError) EnvelopeError() string {
	var env struct {
		Data struct {
			Error string `json:"error"`
		} `json:"data"`
	}
	if err := json.Unmarshal(e.Stdout, &env); err != nil {
		return ""
	}
	return env.Data.Error
}

// bd sync exit codes, documented in `bd sync --help`.
const (
	syncExitConflict  = 2 // Merge conflict; halted, nothing pushed.
	syncExitRetry     = 3 // Push race or busy writer; retry later.
	syncExitStuckWork = 4 // Dirty working set needs an operator.
)

// Error codes returned in structured JSON error responses for actionable
// bd schema failures.
const (
	errCodeSchemaMigrationRequired = "schema_migration_required"
	errCodeSchemaVersionMismatch   = "schema_version_mismatch"
)

// bdFailureInfo describes an actionable, client-safe HTTP error payload
// derived from a failed bd invocation. None of its fields echo raw stderr,
// bucket URIs, or local workspace paths.
type bdFailureInfo struct {
	Status      int    `json:"-"`
	Error       string `json:"error"`
	Code        string `json:"code"`
	Hint        string `json:"hint"`
	Remediation string `json:"remediation"`
}

// classifyBdSchemaError inspects err (including *bdError stderr, JSON envelope
// error, and error string) for known bd/Dolt schema failures.
//
// Semantics:
//   - schema_migration_required -> 409 Conflict: remote database state requires
//     an operator to apply pending migrations before beads-run can serve it.
//   - schema_version_mismatch -> 503 Service Unavailable: this beads-run
//     instance's bd/Dolt version cannot read the remote's newer schema format.
func classifyBdSchemaError(err error) (bdFailureInfo, bool) {
	if err == nil {
		return bdFailureInfo{}, false
	}
	texts := bdErrorTexts(err)
	if containsAnyFold(texts,
		"refusing to auto-apply",
		"pending schema migration",
		"bd will not migrate it automatically",
	) || containsAllFold(texts, "needs ", "schema migration") {
		return bdFailureInfo{
			Status:      http.StatusConflict,
			Error:       "Project database requires a schema migration before Beads Explorer can serve it.",
			Code:        errCodeSchemaMigrationRequired,
			Hint:        "bd refuses to auto-apply pending schema migrations on remote-backed databases. Run the migration once from the project's owning checkout and push to the federated remote.",
			Remediation: "bd migrate schema --force && bd dolt push",
		}, true
	}
	if containsAnyFold(texts,
		"schema skew",
		"does not have column",
		"table has unknown fields",
		"newer than this version of bd",
		"database is newer",
		"client behind",
		"schema version",
	) {
		return bdFailureInfo{
			Status:      http.StatusServiceUnavailable,
			Error:       "Project database uses a newer bd or Dolt schema than this Beads Run instance supports.",
			Code:        errCodeSchemaVersionMismatch,
			Hint:        "The remote database was written by a newer version of bd or Dolt. Upgrade the Beads Run service to a matching bd/Dolt release to read this project.",
			Remediation: "bd version && dolt version",
		}, true
	}
	return bdFailureInfo{}, false
}

func bdErrorTexts(err error) []string {
	var texts []string
	if bdErr, ok := errors.AsType[*bdError](err); ok {
		if bdErr.Stderr != "" {
			texts = append(texts, bdErr.Stderr)
		}
		if envErr := bdErr.EnvelopeError(); envErr != "" {
			texts = append(texts, envErr)
		}
	}
	texts = append(texts, err.Error())
	return texts
}

func containsAnyFold(texts []string, needles ...string) bool {
	for _, text := range texts {
		lower := strings.ToLower(text)
		for _, needle := range needles {
			if strings.Contains(lower, needle) {
				return true
			}
		}
	}
	return false
}

func containsAllFold(texts []string, needles ...string) bool {
	for _, text := range texts {
		lower := strings.ToLower(text)
		matched := true
		for _, needle := range needles {
			if !strings.Contains(lower, needle) {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// issueDependency mirrors one entry of an issue's "dependencies" array in
// `bd list --json` output.
type issueDependency struct {
	IssueID     string `json:"issue_id"`
	DependsOnID string `json:"depends_on_id"`
	Type        string `json:"type"`
}

// issue holds the subset of `bd list --json` fields the service inspects.
// Handlers that merely proxy bd output never decode into this type, so new
// bd fields reach the UI untouched.
type issue struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Status       string            `json:"status"`
	Priority     int               `json:"priority"`
	IssueType    string            `json:"issue_type"`
	Assignee     string            `json:"assignee,omitempty"`
	Parent       string            `json:"parent,omitempty"`
	Labels       []string          `json:"labels,omitempty"`
	Dependencies []issueDependency `json:"dependencies,omitempty"`
	CommentCount int               `json:"comment_count,omitempty"`
}

// decodeIssueList decodes enveloped `bd list --json` output.
func decodeIssueList(out []byte) ([]issue, error) {
	var env struct {
		Data []issue `json:"data"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("decoding bd list output: %w", err)
	}
	return env.Data, nil
}
