// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

func TestFilesWriteWritesJSONInsidePreset(t *testing.T) {
	t.Parallel()

	// Given
	preset := writePreset(t, "a", `
load("@launcher", "files", "json")

def init(ctx):
    files.write("files/root/etc/values.json", json.encode({"version": "1"}))
`)

	// When
	err := New([]Preset{preset}, Launcher(Env{})).Call(t.Context(), "a", "init", starlark.None)
	// Then
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(preset.Dir, "files", "root", "etc", "values.json"))
	if err != nil || string(content) != `{"version":"1"}` {
		t.Fatalf("content = %q, %v; want the encoded values", content, err)
	}
}

func TestFilesWriteRejectsPathOutsidePreset(t *testing.T) {
	t.Parallel()

	// Given
	preset := writePreset(t, "a", `
load("@launcher", "files")

def init(ctx):
    files.write("../escape", "x")
`)

	// When
	err := New([]Preset{preset}, Launcher(Env{})).Call(t.Context(), "a", "init", starlark.None)

	// Then
	if err == nil || !strings.Contains(err.Error(), "outside the preset") {
		t.Fatalf("error = %v, want one about a path outside the preset", err)
	}
}
