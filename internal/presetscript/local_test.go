// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"go.starlark.net/starlark"
)

type fakeLocal struct {
	calls []string
	err   error
}

func (f *fakeLocal) Configure(context.Context, map[string]string) error {
	return f.call("configure")
}

func (f *fakeLocal) Prepare(context.Context, map[string]string) error { return f.call("prepare") }
func (f *fakeLocal) Deploy(context.Context) error                     { return f.call("deploy") }
func (f *fakeLocal) Start(context.Context) error                      { return f.call("start") }
func (f *fakeLocal) Stop(context.Context) error                       { return f.call("stop") }
func (f *fakeLocal) Destroy(context.Context) error                    { return f.call("destroy") }

func (f *fakeLocal) call(name string) error {
	f.calls = append(f.calls, name)

	return f.err
}

func runLocalScript(t *testing.T, local Local, script string) error {
	t.Helper()

	launcher := starlark.StringDict{}
	maps.Copy(launcher, Launcher(Env{Local: local}))
	preset := writePreset(t, "a", `load("@launcher", "local")
`+script)

	return New([]Preset{preset}, launcher).Call(t.Context(), "a", "deploy", starlark.None)
}

func TestLocalModuleRunsLocalRuntimeOperations(t *testing.T) {
	t.Parallel()

	// Given
	local := &fakeLocal{}

	// When
	err := runLocalScript(t, local, `
def deploy(ctx):
    local.configure()
    local.prepare()
    local.deploy()
    local.start()
    local.stop()
    local.destroy()
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if want := []string{
		"configure", "prepare", "deploy", "start", "stop", "destroy",
	}; !slices.Equal(
		local.calls, want,
	) {
		t.Fatalf("calls = %q, want %q", local.calls, want)
	}
}

func TestLocalModuleRaisesDatabaseFailure(t *testing.T) {
	t.Parallel()

	// Given
	databaseErr := errors.New("database failed")
	local := &fakeLocal{err: databaseErr}

	// When
	err := runLocalScript(t, local, `
def deploy(ctx):
    local.deploy()
    local.start()
`)

	// Then
	if !errors.Is(err, databaseErr) || !slices.Equal(local.calls, []string{"deploy"}) {
		t.Fatalf("error = %v, calls = %q; want the database failure to abort", err, local.calls)
	}
}

func TestLocalModuleFailsWithoutLocalRuntime(t *testing.T) {
	t.Parallel()

	// When
	err := runLocalScript(t, nil, `
def deploy(ctx):
    local.deploy()
`)

	// Then
	if !errors.Is(err, errNoLocalRuntime) {
		t.Fatalf("error = %v, want the missing local runtime", err)
	}
}
