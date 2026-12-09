// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/exasol/exasol-personal/internal/presets"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

const (
	ScriptFilename = "preset.star"
	launcherModule = "@launcher"
	librariesDir   = "libraries"
)

// launcherLibraries are the lifecycle libraries scripts load as
//
//	@launcher//<file>.
//
//go:embed libraries/*.star
var launcherLibraries embed.FS

// Preset is one preset or dependency as it is stored in the deployment.
type Preset struct {
	Name         string
	Dir          string
	Dependencies []string
}

// Runtime evaluates the scripts of a deployment's presets.
type Runtime struct {
	order       []Preset
	presets     map[string]Preset
	launcher    starlark.StringDict
	predeclared starlark.StringDict
	modules     map[string]*moduleEntry
}

type moduleEntry struct {
	globals starlark.StringDict
	err     error
}

// New creates a runtime for the given presets. launcher is the module scripts load with
// `load("@launcher", ...)`.
func New(deploymentPresets []Preset, launcher starlark.StringDict) *Runtime {
	byName := make(map[string]Preset, len(deploymentPresets))
	for _, preset := range deploymentPresets {
		byName[preset.Name] = preset
	}

	scriptBuiltins := maps.Clone(predeclared)
	// The launcher's print masks secrets in what scripts print.
	if printBuiltin, ok := launcher["print"]; ok {
		scriptBuiltins["print"] = printBuiltin
	}

	return &Runtime{
		order:       deploymentPresets,
		presets:     byName,
		launcher:    launcher,
		predeclared: scriptBuiltins,
		modules:     map[string]*moduleEntry{},
	}
}

// LoadScripts loads every preset's script, so a script that fails to load
// fails the operation before any preset function runs.
func (r *Runtime) LoadScripts(ctx context.Context) error {
	for _, preset := range r.order {
		if _, err := r.presetGlobals(ctx, preset); err != nil {
			return err
		}
	}

	return nil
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

	thread, err := r.newThread(ctx, preset.Name)
	if err != nil {
		return err
	}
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

	globals, err := r.loadFile(ctx, preset.Name, path, func() ([]byte, error) {
		return os.ReadFile(path)
	})

	return globals, scriptError(ctx, preset.Name, "load", err)
}

// newThread runs code owned by a preset, with that preset's resources layered
// over the launcher's.
func (r *Runtime) newThread(ctx context.Context, owner string) (*starlark.Thread, error) {
	preset := r.presets[owner]
	presetContext, err := presets.LayerContext(ctx, preset.Dir, preset.Name)
	if err != nil {
		return nil, err
	}

	thread := &starlark.Thread{
		Name: owner,
		Load: func(thread *starlark.Thread, module string) (starlark.StringDict, error) {
			return r.load(ctx, ownerOf(thread), module)
		},
	}
	setThreadState(presetContext, thread, preset)

	return thread, nil
}

func (r *Runtime) load(
	ctx context.Context, owner, module string,
) (starlark.StringDict, error) {
	if module == launcherModule {
		return r.launcher, nil
	}
	if file, ok := strings.CutPrefix(module, launcherModule+"//"); ok {
		return r.loadFile(ctx, owner, module, func() ([]byte, error) {
			source, err := launcherLibraries.ReadFile(librariesDir + "/" + file)
			if err != nil {
				return nil, fmt.Errorf("load %q: no such launcher library", module)
			}

			return source, nil
		})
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

	filePath := filepath.Join(r.presets[name].Dir, filepath.FromSlash(file))

	return r.loadFile(ctx, name, filePath, func() ([]byte, error) { return os.ReadFile(filePath) })
}

func (r *Runtime) declares(owner, name string) bool {
	_, known := r.presets[name]

	return known && slices.Contains(r.presets[owner].Dependencies, name)
}

// loadFile executes a script file once and caches its globals, owned by the
// preset whose dependencies the file's loads resolve against.
func (r *Runtime) loadFile(
	ctx context.Context, owner, path string, read func() ([]byte, error),
) (starlark.StringDict, error) {
	if entry, ok := r.modules[path]; ok {
		if entry == nil {
			return nil, fmt.Errorf("cycle in load graph at %s", path)
		}

		return entry.globals, entry.err
	}
	source, err := read()
	if err != nil {
		return nil, err
	}
	thread, err := r.newThread(ctx, owner)
	if err != nil {
		return nil, err
	}

	r.modules[path] = nil
	stop := cancelOnDone(ctx, thread)
	defer stop()
	globals, err := starlark.ExecFileOptions(fileOptions, thread, path, source, r.predeclared)
	r.modules[path] = &moduleEntry{globals: globals, err: err}

	return globals, err
}

var fileOptions = &syntax.FileOptions{
	// A preset exposes the lifecycle functions it loads from a library.
	LoadBindsGlobally: true,
	Set:               true,
	While:             true,
	TopLevelControl:   true,
	GlobalReassign:    true,
	Recursion:         true,
}
