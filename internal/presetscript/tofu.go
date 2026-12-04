// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/util"
	"go.starlark.net/starlark"
)

const (
	tofuResource = "tofu"
	// OpenTofu loads *.auto.tfvars.json files without a -var-file argument.
	tofuValuesFile       = "launcher.auto.tfvars.json"
	tofuDeclarationsFile = "launcher_variables.tf.json"
	// Variable values can hold secrets.
	tofuValuesFileMode = 0o600
)

type tofuRunner struct {
	commands *commandRunner
}

func tofuModule(commands *commandRunner) starlark.Value {
	runner := &tofuRunner{commands: commands}

	return module("tofu", starlark.StringDict{
		"init":       starlark.NewBuiltin("tofu.init", runner.init),
		"apply":      starlark.NewBuiltin("tofu.apply", runner.apply),
		"refresh":    starlark.NewBuiltin("tofu.refresh", runner.refresh),
		"destroy":    starlark.NewBuiltin("tofu.destroy", runner.destroy),
		"outputs":    starlark.NewBuiltin("tofu.outputs", runner.outputs),
		"write_vars": starlark.NewBuiltin("tofu.write_vars", writeTofuVars),
	})
}

func (t *tofuRunner) init(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var updateLockfile bool
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
		"update_lockfile?", &updateLockfile,
	); err != nil {
		return nil, err
	}
	lockfile := "readonly"
	if updateLockfile {
		lockfile = "update"
	}

	return t.run(thread, t.commands, "init", "-input=false", "-lockfile="+lockfile)
}

// apply passes vars as -var arguments, which take precedence over the values
// written by write_vars.
func (t *tofuRunner) apply(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var vars *starlark.Dict
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs, "vars?", &vars); err != nil {
		return nil, err
	}

	command := []string{"apply", "-input=false", "-auto-approve"}
	if vars != nil {
		for _, item := range vars.Items() {
			name, ok := starlark.AsString(item[0])
			if !ok {
				return nil, fmt.Errorf(
					"%s: variable name %s is not a string",
					builtin.Name(),
					item[0],
				)
			}
			value, err := tofuValue(thread, item[1])
			if err != nil {
				return nil, fmt.Errorf("%s: variable %s: %w", builtin.Name(), name, err)
			}
			command = append(command, "-var="+name+"="+value)
		}
	}

	return t.run(thread, t.commands, command...)
}

// tofuValue renders a value as an OpenTofu literal. Strings stay raw, and
// JSON is valid HCL for every other value.
func tofuValue(thread *starlark.Thread, value starlark.Value) (string, error) {
	if text, ok := starlark.AsString(value); ok {
		return text, nil
	}

	return encodeJSON(thread, value)
}

func (t *tofuRunner) refresh(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs); err != nil {
		return nil, err
	}

	return t.run(thread, t.commands, "apply", "-refresh-only", "-input=false", "-auto-approve")
}

func (t *tofuRunner) destroy(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs); err != nil {
		return nil, err
	}

	return t.run(thread, t.commands, "destroy", "-input=false", "-auto-approve")
}

// outputs returns the value of every output. Sensitive values are masked in
// script output, and the command's own output is not shown, since it holds
// them unmasked.
func (t *tofuRunner) outputs(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs); err != nil {
		return nil, err
	}

	quiet := &commandRunner{output: io.Discard, mask: t.commands.mask}
	result, err := t.capture(thread, quiet, "output", "-json")
	if err != nil {
		return nil, err
	}
	var outputs map[string]struct {
		Value     any  `json:"value"`
		Sensitive bool `json:"sensitive"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &outputs); err != nil {
		return nil, fmt.Errorf("%s: %w", builtin.Name(), err)
	}

	values := make(map[string]any, len(outputs))
	for name, output := range outputs {
		values[name] = output.Value
		if output.Sensitive {
			maskStrings(t.commands.mask, output.Value)
		}
	}

	return toStarlark(thread, values)
}

func maskStrings(mask *secretMask, value any) {
	switch typed := value.(type) {
	case string:
		mask.add(typed)
	case map[string]any:
		for _, child := range typed {
			maskStrings(mask, child)
		}
	case []any:
		for _, child := range typed {
			maskStrings(mask, child)
		}
	default:
	}
}

func (t *tofuRunner) run(
	thread *starlark.Thread, commands *commandRunner, args ...string,
) (starlark.Value, error) {
	_, err := t.capture(thread, commands, args...)
	if err != nil {
		return nil, err
	}

	return starlark.None, nil
}

// capture runs OpenTofu in the preset's directory. OpenTofu gets an
// interrupt and is waited for instead of being killed, since stopping it
// mid-apply leaves a stale state lock.
func (*tofuRunner) capture(
	thread *starlark.Thread, commands *commandRunner, args ...string,
) (commandResult, error) {
	ctx := ContextOf(thread)
	binary, err := resource.FromContext(ctx).Resolve(ctx, tofuResource)
	if err != nil {
		return commandResult{}, fmt.Errorf("resource %q: %w", tofuResource, err)
	}

	return commands.capture("tofu "+args[0], io.Discard, io.Discard,
		func(stdout, stderr io.Writer) error {
			cmd := exec.Command(binary, args...) //nolint:noctx // Interrupted, never killed.
			cmd.Dir = PresetOf(thread).Dir
			cmd.Stdout, cmd.Stderr = stdout, stderr

			return util.RunInterruptible(cmd)
		})
}

// writeTofuVars writes the values together with their variable declarations,
// so the preset manifest stays the only place that declares a variable.
func writeTofuVars(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var values *starlark.Dict
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs, "values", &values); err != nil {
		return nil, err
	}

	encoded, err := encodeJSON(thread, values)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", builtin.Name(), err)
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal([]byte(encoded), &parsed); err != nil {
		return nil, fmt.Errorf("%s: %w", builtin.Name(), err)
	}
	declarations := map[string]map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(parsed)) {
		declarations[name] = map[string]any{}
	}
	declarationData, err := json.Marshal(map[string]any{"variable": declarations})
	if err != nil {
		return nil, err
	}

	dir := PresetOf(thread).Dir
	if err := os.WriteFile(
		filepath.Join(dir, tofuValuesFile), []byte(encoded), tofuValuesFileMode,
	); err != nil {
		return nil, err
	}
	if err := os.WriteFile(
		filepath.Join(dir, tofuDeclarationsFile), declarationData, tofuValuesFileMode,
	); err != nil {
		return nil, err
	}

	return starlark.None, nil
}
