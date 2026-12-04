// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/resource/resourcetest"
	"go.starlark.net/starlark"
)

func resolveInScript(t *testing.T, preset Preset, launcherTool string) ([]string, error) {
	t.Helper()

	ctx := resourcetest.NewResolverContext(t, resource.ResourceSpec{
		"tool": {Artifact: map[string]resource.ArtifactSpec{
			"any": {URL: "file://" + launcherTool},
		}},
	})
	rec := &recorder{}

	err := New([]Preset{preset}, launcherWith(rec)).Call(ctx, preset.Name, "deploy", starlark.None)

	return rec.calls, err
}

func TestResourceResolvesPresetOverride(t *testing.T) {
	t.Parallel()

	// Given
	preset := writePreset(t, "a", `
load("@launcher", "record", "resource")

def deploy(ctx):
    record(resource("tool"))
`)
	presetTool := filepath.Join(preset.Dir, "tool")
	writeFile(t, filepath.Join(presetTool, "bin"), "")
	writeFile(t, filepath.Join(preset.Dir, "resources.yaml"),
		"tool:\n  artifact:\n    any:\n      url: ./tool\n")

	// When
	calls, err := resolveInScript(t, preset, t.TempDir())

	// Then
	if err != nil || !slices.Equal(calls, []string{presetTool}) {
		t.Fatalf("resource = %q, %v; want the preset's %q", calls, err, presetTool)
	}
}

func TestResourceFallsBackToLauncherResources(t *testing.T) {
	t.Parallel()

	// Given
	preset := writePreset(t, "a", `
load("@launcher", "record", "resource")

def deploy(ctx):
    record(resource("tool"))
`)
	launcherTool := t.TempDir()

	// When
	calls, err := resolveInScript(t, preset, launcherTool)

	// Then
	if err != nil || !slices.Equal(calls, []string{launcherTool}) {
		t.Fatalf("resource = %q, %v; want the launcher's %q", calls, err, launcherTool)
	}
}

func TestWaitUntilReturnsFirstTrueResult(t *testing.T) {
	t.Parallel()

	// Given
	script := `
def deploy(ctx):
    attempts = []
    def ready():
        attempts.append(1)
        return len(attempts) == 3 and "ready"
    record(wait.until(ready, every = 0.001, timeout = "5s"))
`

	// When
	calls, err := runScript(t.Context(), t, script)

	// Then
	if err != nil || !slices.Equal(calls, []string{"ready"}) {
		t.Fatalf("result = %q, %v; want [ready]", calls, err)
	}
}

func TestWaitUntilFailsWhenTimeoutExpires(t *testing.T) {
	t.Parallel()

	// Given
	script := `
def deploy(ctx):
    wait.until(lambda: False, every = 0.001, timeout = 0.01)
`

	// When
	_, err := runScript(t.Context(), t, script)

	// Then
	if !errors.Is(err, errWaitTimeout) || !strings.Contains(err.Error(), "timed out after 10ms") {
		t.Fatalf("error = %v, want an expired timeout", err)
	}
}
