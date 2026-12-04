// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

const (
	ScriptFilename = "preset.star"
	launcherModule = "@launcher"
)

// Preset is one preset or dependency as it is stored in the deployment.
type Preset struct {
	Name         string
	Dir          string
	Dependencies []string
}

// Runtime evaluates the scripts of a deployment's presets.
type Runtime struct {
	presets  map[string]Preset
	launcher starlark.StringDict
	modules  map[string]*moduleEntry
}

type moduleEntry struct {
	globals starlark.StringDict
	err     error
}

// New creates a runtime for presets. launcher is the module scripts load with
// `load("@launcher", ...)`.
func New(presets []Preset, launcher starlark.StringDict) *Runtime {
	byName := make(map[string]Preset, len(presets))
	for _, preset := range presets {
		byName[preset.Name] = preset
	}

	return &Runtime{
		presets:  byName,
		launcher: launcher,
		modules:  map[string]*moduleEntry{},
	}
}

// Call runs the lifecycle function of the named preset with value as its only
// argument. A preset without a script, or a script that does not define the
// function, does nothing.
func (r *Runtime) Call(
	ctx context.Context, presetName, function string, value starlark.Value,
) error {
	preset, ok := r.presets[presetName]
	if !ok {
		return fmt.Errorf("unknown preset %q", presetName)
	}

	globals, err := r.presetGlobals(ctx, preset)
	if err != nil {
		return err
	}

	callable, ok := globals[function].(starlark.Callable)
	if !ok {
		return nil
	}

	thread := r.newThread(ctx, preset.Name)
	stop := cancelOnDone(ctx, thread)
	defer stop()
	_, err = starlark.Call(thread, callable, starlark.Tuple{value}, nil)

	return scriptError(ctx, preset.Name, function, err)
}

func (r *Runtime) presetGlobals(
	ctx context.Context, preset Preset,
) (starlark.StringDict, error) {
	path := filepath.Join(preset.Dir, ScriptFilename)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return starlark.StringDict{}, nil
	}

	globals, err := r.loadFile(ctx, preset.Name, path)

	return globals, scriptError(ctx, preset.Name, "load", err)
}

func (r *Runtime) newThread(ctx context.Context, owner string) *starlark.Thread {
	thread := &starlark.Thread{
		Name: owner,
		Load: func(thread *starlark.Thread, module string) (starlark.StringDict, error) {
			return r.load(ctx, ownerOf(thread), module)
		},
	}
	setThreadState(ctx, thread, r.presets[owner])

	return thread
}

func (r *Runtime) load(
	ctx context.Context, owner, module string,
) (starlark.StringDict, error) {
	if module == launcherModule {
		return r.launcher, nil
	}

	name, file, ok := strings.Cut(strings.TrimPrefix(module, "@"), "//")
	if !ok || !strings.HasPrefix(module, "@") || !filepath.IsLocal(file) {
		return nil, fmt.Errorf(
			"load %q: modules are named @launcher or @<dependency>//<file>", module,
		)
	}
	if !r.declares(owner, name) {
		return nil, fmt.Errorf(
			"load %q: %q is not a declared dependency of preset %q", module, name, owner,
		)
	}

	return r.loadFile(ctx, name, filepath.Join(r.presets[name].Dir, filepath.FromSlash(file)))
}

func (r *Runtime) declares(owner, name string) bool {
	_, known := r.presets[name]

	return known && slices.Contains(r.presets[owner].Dependencies, name)
}

// loadFile executes a script file once and caches its globals, owned by the
// preset whose dependencies the file's loads resolve against.
func (r *Runtime) loadFile(
	ctx context.Context, owner, path string,
) (starlark.StringDict, error) {
	if entry, ok := r.modules[path]; ok {
		if entry == nil {
			return nil, fmt.Errorf("cycle in load graph at %s", path)
		}

		return entry.globals, entry.err
	}
	r.modules[path] = nil

	source, err := os.ReadFile(path)
	if err != nil {
		delete(r.modules, path)

		return nil, err
	}

	thread := r.newThread(ctx, owner)
	stop := cancelOnDone(ctx, thread)
	defer stop()
	globals, err := starlark.ExecFileOptions(fileOptions, thread, path, source, predeclared)
	r.modules[path] = &moduleEntry{globals: globals, err: err}

	return globals, err
}

var fileOptions = &syntax.FileOptions{
	Set:             true,
	While:           true,
	TopLevelControl: true,
	GlobalReassign:  true,
	Recursion:       true,
}
