// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"os"
	"path/filepath"
	"testing"

	"go.starlark.net/starlark"
)

func writePreset(t *testing.T, name, script string) Preset {
	t.Helper()

	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("create preset: %v", err)
	}
	if script != "" {
		writeFile(t, filepath.Join(dir, ScriptFilename), script)
	}

	return Preset{Name: name, Dir: dir}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// recorder is a launcher module whose `record` builtin collects its arguments.
type recorder struct{ calls []string }

func (r *recorder) module() starlark.StringDict {
	return starlark.StringDict{
		"record": starlark.NewBuiltin("record", func(
			_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple,
		) (starlark.Value, error) {
			for _, arg := range args {
				text, _ := starlark.AsString(arg)
				r.calls = append(r.calls, text)
			}

			return starlark.None, nil
		}),
	}
}

func TestCallRunsDefinedFunctionWithLauncherModule(t *testing.T) {
	t.Parallel()

	// Given
	rec := &recorder{}
	preset := writePreset(t, "a", `
load("@launcher", "record")

def deploy(ctx):
    record("deploy", ctx)
`)
	runtime := New([]Preset{preset}, rec.module())

	// When
	err := runtime.Call(t.Context(), "a", "deploy", starlark.String("value"))
	// Then
	if err != nil {
		t.Fatalf("call deploy: %v", err)
	}
	if len(rec.calls) != 2 || rec.calls[0] != "deploy" || rec.calls[1] != "value" {
		t.Fatalf("calls = %v, want [deploy value]", rec.calls)
	}
}

func TestCallWithUndefinedFunctionDoesNothing(t *testing.T) {
	t.Parallel()

	// Given
	rec := &recorder{}
	preset := writePreset(t, "a", `
load("@launcher", "record")

def deploy(ctx):
    record("deploy")
`)
	runtime := New([]Preset{preset}, rec.module())

	// When
	err := runtime.Call(t.Context(), "a", "stop", starlark.None)
	// Then
	if err != nil {
		t.Fatalf("call stop: %v", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("calls = %v, want none", rec.calls)
	}
}

func TestCallWithoutScriptDoesNothing(t *testing.T) {
	t.Parallel()

	// Given
	runtime := New([]Preset{writePreset(t, "b", "")}, starlark.StringDict{})

	// When
	err := runtime.Call(t.Context(), "b", "deploy", starlark.None)
	// Then
	if err != nil {
		t.Fatalf("call deploy: %v", err)
	}
}

func TestCallLoadsScriptOnceAcrossFunctions(t *testing.T) {
	t.Parallel()

	// Given
	rec := &recorder{}
	preset := writePreset(t, "a", `
load("@launcher", "record")

record("load")

def deploy(ctx):
    record("deploy")

def install(ctx):
    record("install")
`)
	runtime := New([]Preset{preset}, rec.module())

	// When
	err := runtime.Call(t.Context(), "a", "deploy", starlark.None)
	if err == nil {
		err = runtime.Call(t.Context(), "a", "install", starlark.None)
	}

	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	want := []string{"load", "deploy", "install"}
	if len(rec.calls) != len(want) {
		t.Fatalf("calls = %v, want %v", rec.calls, want)
	}
	for index := range want {
		if rec.calls[index] != want[index] {
			t.Fatalf("calls = %v, want %v", rec.calls, want)
		}
	}
}
