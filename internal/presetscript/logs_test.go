// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

type logRecord struct {
	level   slog.Level
	message string
}

type recordHandler struct{ records []logRecord }

func (*recordHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordHandler) Handle(_ context.Context, record slog.Record) error {
	h.records = append(h.records, logRecord{record.Level, record.Message})

	return nil
}

func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordHandler) WithGroup(string) slog.Handler      { return h }

func captureLogs(t *testing.T) *recordHandler {
	t.Helper()

	handler := &recordHandler{}
	original := slog.Default()
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(original) })

	return handler
}

func (h *recordHandler) messages(level slog.Level) []string {
	var messages []string
	for _, record := range h.records {
		if record.level == level {
			messages = append(messages, record.message)
		}
	}

	return messages
}

//nolint:paralleltest // Replaces the process-wide default logger.
func TestRunReportsMatchingLineWithCaptureGroups(t *testing.T) {
	// Given
	logs := captureLogs(t)
	script := `
STEP = log.match("STEP: (.+)", "$1")

def deploy(ctx):
    run([ctx["helper"], "noise", "STEP: Installing"], env = {"` + helperEnv + `": "lines"},
        log = [STEP])
`

	// When
	_, err := runScript(t.Context(), t, script)
	// Then
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := logs.messages(slog.LevelInfo); len(got) != 1 || got[0] != "Installing" {
		t.Fatalf("info messages = %q, want [Installing]", got)
	}
}

//nolint:paralleltest // Replaces the process-wide default logger.
func TestRunReportsErrorPatternWithoutFailing(t *testing.T) {
	// Given
	logs := captureLogs(t)
	script := `
def deploy(ctx):
    run([ctx["helper"], "ERROR: disk full"], env = {"` + helperEnv + `": "lines"},
        log = [log.match("ERROR: (.+)", "$1", level = "error")])
`

	// When
	_, err := runScript(t.Context(), t, script)
	// Then
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := logs.messages(slog.LevelError); len(got) != 1 || got[0] != "disk full" {
		t.Fatalf("error messages = %q, want [disk full]", got)
	}
}

//nolint:paralleltest // Replaces the process-wide default logger.
func TestRunStripsCarriageReturnFromMessages(t *testing.T) {
	// Given
	logs := captureLogs(t)
	script := `
def deploy(ctx):
    run([ctx["helper"], "STEP: Done"], env = {"` + helperEnv + `": "lines"},
        log = [log.match("STEP: (.+)$", "<$1>")])
`

	// When
	_, err := runScript(t.Context(), t, script)
	// Then
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := logs.messages(slog.LevelInfo); len(got) != 1 || got[0] != "<Done>" {
		t.Fatalf("info messages = %q, want [<Done>]", got)
	}
}

func TestInvalidPatternFailsWhenScriptLoads(t *testing.T) {
	t.Parallel()

	// Given
	rec := &recorder{}
	modules := rec.module()
	modules["log"] = Launcher(Env{})["log"]
	preset := writePreset(t, "a", `
load("@launcher", "log", "record")

BROKEN = log.match("(unclosed", "x")

def deploy(ctx):
    record("deploy")
`)

	// When
	err := New([]Preset{preset}, modules).Call(t.Context(), "a", "deploy", starlark.None)

	// Then
	if err == nil || !strings.Contains(err.Error(), `invalid pattern "(unclosed"`) {
		t.Fatalf("error = %v, want one naming the invalid pattern", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("calls = %v, want no function to run", rec.calls)
	}
}

//nolint:paralleltest // Replaces the process-wide default logger.
func TestLogInfoAndWarnReportAtTheirLevels(t *testing.T) {
	// Given
	logs := captureLogs(t)
	script := `
def deploy(ctx):
    log.info("started")
    log.warn("slow")
`

	// When
	_, err := runScript(t.Context(), t, script)
	// Then
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	info, warn := logs.messages(slog.LevelInfo), logs.messages(slog.LevelWarn)
	if len(info) != 1 || info[0] != "started" || len(warn) != 1 || warn[0] != "slow" {
		t.Fatalf("info = %q, warn = %q; want [started] and [slow]", info, warn)
	}
}
