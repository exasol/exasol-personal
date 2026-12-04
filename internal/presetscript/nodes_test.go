// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

// publishHelperNodes is a script prefix that publishes nodes whose command
// access runs the test binary in the given helper mode.
func publishHelperNodes(mode string, names ...string) string {
	var script strings.Builder
	_, _ = script.WriteString("\ndef publish(ctx):\n")
	for _, name := range names {
		fmt.Fprintf(&script, `    deployment.set_node(%q, access = {
        "kind": "command", "executable": ctx["helper"], "exec": [%q, %q],
    })
`, name, helperArg, mode)
	}

	return script.String()
}

func TestNodeExecRunsCommandThroughCommandAccess(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	calls, err := runDeploymentScript(t, dir, nil, publishHelperNodes("args", "n11", "n12", "x1")+`
def deploy(ctx):
    publish(ctx)
    results = node.exec("n1*", ["uname", "-a"])
    for name, result in results.items():
        record(name, result.stdout)
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	want := []string{"n11", "uname\n-a", "n12", "uname\n-a"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls = %q, want the command run on each matching node", calls)
	}
}

func TestNodeExecRunsPresetFileFromStandardInput(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	calls, err := runDeploymentScript(t, dir, nil, publishHelperNodes("stdin", "n11")+`
def deploy(ctx):
    publish(ctx)
    record(node.exec("n11", file = "install.sh")["n11"].stdout)
`, withPresetFile("install.sh", "echo one\r\necho two\r\n"))
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !slices.Equal(calls, []string{"echo one\necho two\n"}) {
		t.Fatalf("calls = %q, want the file with Unix line endings", calls)
	}
}

func TestNodeExecRunsInParallel(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	calls, err := runDeploymentScript(t, dir, nil, publishHelperNodes("args", "n11", "n12")+`
def deploy(ctx):
    publish(ctx)
    record(*node.exec("*", ["true"], parallel = True).keys())
`)

	// Then
	if err != nil || !slices.Equal(calls, []string{"n11", "n12"}) {
		t.Fatalf("calls = %q, %v; want results of both nodes", calls, err)
	}
}

func TestNodeExecFailsWhenNoNodeMatches(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	_, err := runDeploymentScript(t, dir, nil, publishHelperNodes("args", "n11")+`
def deploy(ctx):
    publish(ctx)
    node.exec("db*", ["true"])
`)

	// Then
	if err == nil || !strings.Contains(err.Error(), `no node matches "db*"`) {
		t.Fatalf("error = %v, want one naming the pattern", err)
	}
}

func TestNodeExecFailsWithNodeName(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	_, err := runDeploymentScript(t, dir, nil, publishHelperNodes("exit", "n11")+`
def deploy(ctx):
    publish(ctx)
    node.exec("n11", ["3"])
`)

	// Then
	if err == nil || !strings.Contains(err.Error(), "node n11: command") {
		t.Fatalf("error = %v, want one naming the node", err)
	}
}

//nolint:paralleltest // Replaces the process-wide default logger.
func TestNodeExecReportsOutputThroughLogPatterns(t *testing.T) {
	// Given
	logs := captureLogs(t)
	dir := t.TempDir()

	// When
	_, err := runDeploymentScript(t, dir, nil, publishHelperNodes("lines", "n11")+`
def deploy(ctx):
    publish(ctx)
    node.exec("n11", ["STEP: install"], log = [log.match("STEP: (.+)", "$1")])
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got := logs.messages(slog.LevelInfo); !slices.Contains(got, "host(n11): install") {
		t.Fatalf("logs = %q, want the matched line with the node prefix", got)
	}
}
