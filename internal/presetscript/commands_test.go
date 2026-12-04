// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"go.starlark.net/starlark"
)

func launcherWith(rec *recorder) starlark.StringDict {
	modules := rec.module()
	maps.Copy(modules, Launcher(Env{}))

	return modules
}

// runScript runs deploy(ctx) of a preset script with ctx["helper"] naming the
// test binary, and returns what the script stored with record().
func runScript(ctx context.Context, t *testing.T, script string) ([]string, error) {
	t.Helper()

	rec := &recorder{}
	preset := writePreset(t, "a", `load("@launcher", "record", "run", "host", "path", "log", "wait")
`+script)
	value := starlark.NewDict(1)
	if err := value.SetKey(starlark.String("helper"), starlark.String(os.Args[0])); err != nil {
		t.Fatalf("build ctx: %v", err)
	}

	err := New([]Preset{preset}, launcherWith(rec)).Call(ctx, "a", "deploy", value)

	return rec.calls, err
}

func TestRunPassesArgumentWithSpacesUnchanged(t *testing.T) {
	t.Parallel()

	// Given
	script := `
def deploy(ctx):
    result = run([ctx["helper"], "one arg", "two"], env = {"` + helperEnv + `": "args"})
    record(result.stdout)
`

	// When
	calls, err := runScript(t.Context(), t, script)
	// Then
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !slices.Equal(calls, []string{"one arg\ntwo"}) {
		t.Fatalf("stdout = %q, want the arguments unchanged", calls)
	}
}

func TestRunFailsOnCheckedNonZeroExit(t *testing.T) {
	t.Parallel()

	// Given
	script := `
def deploy(ctx):
    run([ctx["helper"], "3"], env = {"` + helperEnv + `": "exit"})
`

	// When
	_, err := runScript(t.Context(), t, script)

	// Then
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok || exitErr.ExitCode() != 3 {
		t.Fatalf("error = %v, want exit code 3", err)
	}
	if !strings.Contains(err.Error(), "helper failed") {
		t.Fatalf("error = %v, want the command's error output", err)
	}
}

func TestRunWithoutCheckReturnsCodeAndOutput(t *testing.T) {
	t.Parallel()

	// Given
	script := `
def deploy(ctx):
    result = run([ctx["helper"], "4"], env = {"` + helperEnv + `": "exit"}, check = False)
    record(str(result.code), result.stderr)
`

	// When
	calls, err := runScript(t.Context(), t, script)
	// Then
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !slices.Equal(calls, []string{"4", "helper failed"}) {
		t.Fatalf("result = %q, want code 4 and the error output", calls)
	}
}

func TestRunInheritsEnvironmentAndAddsVariables(t *testing.T) {
	t.Parallel()

	// Given
	script := `
def deploy(ctx):
    for name in ["PATH", "EXTRA"]:
        result = run([ctx["helper"], name], env = {"` + helperEnv + `": "env", "EXTRA": "x"})
        record(result.stdout)
`

	// When
	calls, err := runScript(t.Context(), t, script)
	// Then
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(calls) != 2 || calls[0] != os.Getenv("PATH") || calls[1] != "x" {
		t.Fatalf("environment = %q, want the inherited PATH and EXTRA=x", calls)
	}
}

func TestRunStopsCommandOnCancellation(t *testing.T) {
	t.Parallel()

	// Given
	script := `
def deploy(ctx):
    run([ctx["helper"]], env = {"` + helperEnv + `": "sleep"})
`
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()

	// When
	_, err := runScript(ctx, t, script)

	// Then
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want the context's cancellation", err)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatal("command kept running after cancellation")
	}
}

func TestCommandArgvRunsShellStringThroughHostShell(t *testing.T) {
	t.Parallel()

	for goos, want := range map[string][]string{
		"windows": {"cmd", "/c", "echo hi"},
		"linux":   {"sh", "-c", "echo hi"},
	} {
		// When
		argv, err := commandArgv(starlark.String("echo hi"), true, goos)

		// Then
		if err != nil || !slices.Equal(argv, want) {
			t.Fatalf("%s: argv = %q, %v; want %q", goos, argv, err, want)
		}
	}
}

func TestHostAndPathDescribeTheHost(t *testing.T) {
	t.Parallel()

	// Given
	script := `
def deploy(ctx):
    record(host.os, host.arch, path.join("a", "b"))
`

	// When
	calls, err := runScript(t.Context(), t, script)

	// Then
	want := []string{runtime.GOOS, runtime.GOARCH, filepath.Join("a", "b")}
	if err != nil || !slices.Equal(calls, want) {
		t.Fatalf("calls = %q, %v; want %q", calls, err, want)
	}
}
