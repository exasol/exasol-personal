// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/resource/resourcetest"
	"go.starlark.net/starlark"
)

type tofuRun struct {
	preset Preset
	calls  []string
	output string
}

// runTofuScript runs deploy() of a script whose `tofu` resource is the test
// binary, acting in the helper mode set in the environment.
func runTofuScript(t *testing.T, script string) (tofuRun, error) {
	t.Helper()

	ctx := resourcetest.NewResolverContext(t, resource.ResourceSpec{
		"tofu": {Artifact: map[string]resource.ArtifactSpec{
			"any": {URL: "file://" + os.Args[0]},
		}},
	})
	rec := &recorder{}
	var output bytes.Buffer
	launcher := rec.module()
	maps.Copy(launcher, Launcher(Env{Output: &output}))
	preset := writePreset(t, "a", `load("@launcher", "record", "tofu")
`+script)

	err := New([]Preset{preset}, launcher).Call(ctx, "a", "deploy", starlark.None)

	return tofuRun{preset, rec.calls, output.String()}, err
}

func readJSONFile(t *testing.T, path string) any {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	return value
}

func TestWriteVarsWritesValuesAndDeclarations(t *testing.T) {
	t.Parallel()

	// When
	run, err := runTofuScript(t, `
def deploy(ctx):
    tofu.write_vars({"cluster_size": 3, "instance_type": "t3.large"})
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	values := readJSONFile(t, filepath.Join(run.preset.Dir, "launcher.auto.tfvars.json"))
	wantValues := map[string]any{"cluster_size": 3.0, "instance_type": "t3.large"}
	if !reflect.DeepEqual(values, wantValues) {
		t.Fatalf("values = %v, want %v", values, wantValues)
	}
	declarations := readJSONFile(t, filepath.Join(run.preset.Dir, "launcher_variables.tf.json"))
	wantDeclarations := map[string]any{"variable": map[string]any{
		"cluster_size": map[string]any{}, "instance_type": map[string]any{},
	}}
	if !reflect.DeepEqual(declarations, wantDeclarations) {
		t.Fatalf("declarations = %v, want %v", declarations, wantDeclarations)
	}
}

func TestInitPassesLockfileMode(t *testing.T) {
	// Given
	t.Setenv(helperEnv, "args")

	// When
	run, err := runTofuScript(t, `
def deploy(ctx):
    tofu.init()
    tofu.init(update_lockfile = True)
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	want := "init\n-input=false\n-lockfile=readonlyinit\n-input=false\n-lockfile=update"
	if run.output != want {
		t.Fatalf("tofu arguments = %q, want readonly then update", run.output)
	}
}

func TestOutputsMasksSensitiveValues(t *testing.T) {
	// Given
	t.Setenv(helperEnv, "env")
	t.Setenv("output", `{
		"host": {"value": "10.0.0.1", "sensitive": false},
		"password": {"value": "tofu-secret", "sensitive": true}
	}`)

	// When
	run, err := runTofuScript(t, `
load("@launcher", "run")

def deploy(ctx):
    outputs = tofu.outputs()
    record(outputs["host"], outputs["password"])
    run([ctx_helper(), "password=" + outputs["password"]], env = {"`+helperEnv+`": "args"})

def ctx_helper():
    return "`+filepath.ToSlash(os.Args[0])+`"
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !slices.Equal(run.calls, []string{"10.0.0.1", "tofu-secret"}) {
		t.Fatalf("calls = %q, want the output values", run.calls)
	}
	if run.output != "password=***" {
		t.Fatalf("output = %q, want only the masked command output", run.output)
	}
}
