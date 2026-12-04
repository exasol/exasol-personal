// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.starlark.net/starlark"
)

type primitiveError struct{ code int }

func (*primitiveError) Error() string { return "primitive failed" }

func TestCallErrorUnwrapsToPrimitiveError(t *testing.T) {
	t.Parallel()

	// Given
	launcher := starlark.StringDict{
		"broken": starlark.NewBuiltin("broken", func(
			*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple,
		) (starlark.Value, error) {
			return nil, &primitiveError{code: 7}
		}),
	}
	preset := writePreset(t, "a", `
load("@launcher", "broken")

def helper():
    broken()

def deploy(ctx):
    helper()
`)

	// When
	err := New([]Preset{preset}, launcher).Call(t.Context(), "a", "deploy", starlark.None)

	// Then
	primitiveErr, ok := errors.AsType[*primitiveError](err)
	if !ok || primitiveErr.code != 7 {
		t.Fatalf("error = %v, want the primitive's error", err)
	}
}

func TestCallReportsFailMessage(t *testing.T) {
	t.Parallel()

	// Given
	preset := writePreset(t, "a", `
def deploy(ctx):
    fail("credentials", "missing")
`)

	// When
	err := New([]Preset{preset}, starlark.StringDict{}).
		Call(t.Context(), "a", "deploy", starlark.None)

	// Then
	if err == nil || !strings.HasSuffix(err.Error(), ": credentials missing") ||
		strings.Contains(err.Error(), "fail:") {
		t.Fatalf("error = %v, want the script's message", err)
	}
}

//nolint:paralleltest // Replaces the process-wide default logger.
func TestCallLogsBacktraceAtDebugLevel(t *testing.T) {
	// Given
	var logs bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	})))
	defer slog.SetDefault(original)
	preset := writePreset(t, "a", `
def deploy(ctx):
    fail("boom")
`)

	// When
	err := New([]Preset{preset}, starlark.StringDict{}).
		Call(t.Context(), "a", "deploy", starlark.None)

	// Then
	if err == nil {
		t.Fatal("call succeeded, want a failure")
	}
	if !strings.Contains(logs.String(), ScriptFilename+":3:9: in deploy") {
		t.Fatalf("debug log = %q, want the script file and line", logs.String())
	}
}

func TestCallStopsWhenContextIsCancelled(t *testing.T) {
	t.Parallel()

	// Given
	preset := writePreset(t, "a", `
def deploy(ctx):
    while True:
        pass
`)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	// When
	err := New([]Preset{preset}, starlark.StringDict{}).Call(ctx, "a", "deploy", starlark.None)

	// Then
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want the context's cancellation", err)
	}
}
