package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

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
