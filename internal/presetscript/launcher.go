// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"fmt"
	"io"
	"path/filepath"
	"runtime"

	"github.com/exasol/exasol-personal/internal/config"
	starlarkjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

// Env is what the launcher primitives need from the operation that runs a
// script.
type Env struct {
	// Output receives the output of commands that scripts run.
	Output     io.Writer
	Deployment config.DeploymentDir
	Local      Local
}

// Launcher returns the module scripts load with `load("@launcher", ...)`.
func Launcher(env Env) starlark.StringDict {
	if env.Output == nil {
		env.Output = io.Discard
	}
	mask := &secretMask{}
	// Commands on several nodes write to the output at the same time.
	commands := &commandRunner{output: &lockedWriter{writer: env.Output}, mask: mask}
	deployment := &deploymentModule{dir: env.Deployment, mask: mask}

	return starlark.StringDict{
		"run":        starlark.NewBuiltin("run", commands.run),
		"log":        logModule(mask),
		"print":      starlark.NewBuiltin("print", mask.printBuiltin),
		"deployment": deployment.value(),
		"node":       nodeModule(commands, env.Deployment),
		"tofu":       tofuModule(commands),
		"local":      localModule(env.Local),
		"resource":   starlark.NewBuiltin("resource", resolveResource),
		"files":      filesModule(),
		"json":       starlarkjson.Module,
		"wait":       waitModule(),
		"host": module("host", starlark.StringDict{
			"os":   starlark.String(runtime.GOOS),
			"arch": starlark.String(runtime.GOARCH),
		}),
		"path": module("path", starlark.StringDict{
			"join": starlark.NewBuiltin("path.join", pathJoin),
		}),
	}
}

func module(name string, members starlark.StringDict) *starlarkstruct.Module {
	return &starlarkstruct.Module{Name: name, Members: members}
}

func pathJoin(
	_ *starlark.Thread, builtin *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if len(kwargs) > 0 {
		return nil, starlark.UnpackArgs(builtin.Name(), nil, kwargs)
	}

	parts := make([]string, len(args))
	for index, arg := range args {
		part, ok := starlark.AsString(arg)
		if !ok {
			return nil, fmt.Errorf(
				"%s: argument %d must be a string, got %s", builtin.Name(), index+1, arg.Type(),
			)
		}
		parts[index] = part
	}

	return starlark.String(filepath.Join(parts...)), nil
}
