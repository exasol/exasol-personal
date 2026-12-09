// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

// fakePrimitives records each call of a primitive as `module.name(args)`.
type fakePrimitives struct{ calls []string }

func (f *fakePrimitives) builtin(name string, result starlark.Value) *starlark.Builtin {
	return starlark.NewBuiltin(name, func(
		_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		parts := make([]string, 0, len(args)+len(kwargs))
		for _, arg := range args {
			parts = append(parts, arg.String())
		}
		for _, kwarg := range kwargs {
			key, _ := starlark.AsString(kwarg[0])
			parts = append(parts, fmt.Sprintf("%s=%s", key, kwarg[1]))
		}
		f.calls = append(f.calls, name+"("+strings.Join(parts, ", ")+")")
		if result == nil {
			return starlark.None, nil
		}

		return result, nil
	})
}

func (f *fakePrimitives) module(name string, results map[string]starlark.Value,
	members ...string,
) *starlarkstruct.Module {
	dict := starlark.StringDict{}
	for _, member := range members {
		dict[member] = f.builtin(name+"."+member, results[member])
	}

	return module(name, dict)
}

// runLibrary runs the given lifecycle functions of a preset that loads them
// from a launcher library.
func runLibrary(
	t *testing.T, launcher starlark.StringDict, library string, functions ...string,
) {
	t.Helper()

	preset := writePreset(t, "a", fmt.Sprintf("load(%q, %s)\n", library,
		strings.Join(quoted(functions), ", ")))
	runtime := New([]Preset{preset}, launcher)
	vars := starlark.NewDict(1)
	if err := vars.SetKey(starlark.String("cluster_size"), starlark.MakeInt(1)); err != nil {
		t.Fatalf("build vars: %v", err)
	}
	deployment := starlarkstruct.FromStringDict(starlarkstruct.Default, starlark.StringDict{
		"id":               starlark.String("d1"),
		"cluster_identity": starlark.String("c1"),
		"created_at":       starlark.String("2026-01-01T00:00:00Z"),
	})
	ctx := starlarkstruct.FromStringDict(starlarkstruct.Default, starlark.StringDict{
		"vars": vars, "deployment": deployment,
	})

	for _, function := range functions {
		if err := runtime.Call(t.Context(), "a", function, ctx); err != nil {
			t.Fatalf("%s: %v", function, err)
		}
	}
}

func quoted(values []string) []string {
	result := make([]string, len(values))
	for index, value := range values {
		result[index] = fmt.Sprintf("%q", value)
	}

	return result
}

func TestTofuLibraryRunsOpenTofuLifecycle(t *testing.T) {
	t.Parallel()

	// Given
	fake := &fakePrimitives{}
	outputs, err := toStarlark(&starlark.Thread{}, map[string]any{
		"nodes":   map[string]any{"n11": map[string]any{"publicIp": "10.0.0.1"}},
		"secrets": map[string]any{"dbPassword": "secret"},
	})
	if err != nil {
		t.Fatalf("build outputs: %v", err)
	}
	launcher := starlark.StringDict{
		"tofu": fake.module("tofu", map[string]starlark.Value{"outputs": outputs},
			"write_vars", "init", "apply", "outputs", "destroy"),
		"deployment": fake.module("deployment", nil, "set_node", "set_secrets"),
	}

	// When
	runLibrary(t, launcher, "@launcher//tofu.star", "deploy", "start", "stop", "destroy")

	// Then
	publish := []string{
		"tofu.outputs()",
		`deployment.set_node("n11", publicIp="10.0.0.1")`,
		`deployment.set_secrets(dbPassword="secret")`,
	}
	want := slices.Concat(
		[]string{
			`tofu.write_vars({"cluster_size": 1, "deployment_id": "d1", ` +
				`"cluster_identity": "c1", "deployment_created_at": "2026-01-01T00:00:00Z"})`,
			"tofu.init(update_lockfile=False)",
			"tofu.apply()",
		},
		publish,
		[]string{"tofu.init()", `tofu.apply(vars={"power_state": "running"})`},
		publish,
		[]string{"tofu.init()", `tofu.apply(vars={"power_state": "stopped"})`},
		[]string{"tofu.init()", "tofu.destroy()"},
	)
	if !slices.Equal(fake.calls, want) {
		t.Fatalf("calls = %q\nwant %q", fake.calls, want)
	}
}

func TestLocalLibraryRunsLocalRuntimeLifecycle(t *testing.T) {
	t.Parallel()

	// Given
	fake := &fakePrimitives{}
	launcher := starlark.StringDict{
		"local": fake.module(
			"local", nil, "configure", "prepare", "deploy", "start", "stop", "destroy",
		),
	}

	// When
	runLibrary(t, launcher, "@launcher//local.star",
		"init", "prepare", "deploy", "start", "stop", "destroy")

	// Then
	want := []string{
		`local.configure({"cluster_size": 1})`,
		`local.prepare({"cluster_size": 1})`,
		"local.deploy()",
		`local.configure({"cluster_size": 1})`,
		"local.start()",
		"local.stop()",
		"local.destroy()",
	}
	if !slices.Equal(fake.calls, want) {
		t.Fatalf("calls = %q, want %q", fake.calls, want)
	}
}

func TestPresetOverridesLibraryFunction(t *testing.T) {
	t.Parallel()

	// Given
	fake := &fakePrimitives{}
	launcher := starlark.StringDict{
		"local":  fake.module("local", nil, "deploy", "start"),
		"record": fake.builtin("record", nil),
	}
	preset := writePreset(t, "a", `
load("@launcher", "local", "record")
load("@launcher//local.star", "deploy")

def start(ctx):
    record("own start")
`)
	runtime := New([]Preset{preset}, launcher)

	// When
	deployErr := runtime.Call(t.Context(), "a", "deploy", starlark.None)
	startErr := runtime.Call(t.Context(), "a", "start", starlark.None)

	// Then
	if deployErr != nil || startErr != nil {
		t.Fatalf("call: %v, %v", deployErr, startErr)
	}
	if want := []string{"local.deploy()", `record("own start")`}; !slices.Equal(fake.calls, want) {
		t.Fatalf("calls = %q, want %q", fake.calls, want)
	}
}

func TestUnknownLauncherLibraryFailsToLoad(t *testing.T) {
	t.Parallel()

	// Given
	preset := writePreset(t, "a", `load("@launcher//missing.star", "deploy")
`)

	// When
	err := New([]Preset{preset}, starlark.StringDict{}).
		Call(t.Context(), "a", "deploy", starlark.None)

	// Then
	if err == nil || !strings.Contains(err.Error(), "no such launcher library") {
		t.Fatalf("error = %v, want one naming the missing library", err)
	}
}
