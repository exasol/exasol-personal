// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"fmt"
	"os"
	"path/filepath"

	"go.starlark.net/starlark"
)

const (
	generatedDirMode  = 0o750
	generatedFileMode = 0o600
)

func filesModule() starlark.Value {
	return module("files", starlark.StringDict{
		"write": starlark.NewBuiltin("files.write", writePresetFile),
	})
}

// writePresetFile writes a file inside the running preset, such as a generated file
// under `files/` that the launcher merges into the deployment.
func writePresetFile(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var file, content string
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
		"path", &file, "content", &content,
	); err != nil {
		return nil, err
	}
	if !filepath.IsLocal(file) {
		return nil, fmt.Errorf("file %q is outside the preset", file)
	}

	path := filepath.Join(PresetOf(thread).Dir, file)
	if err := os.MkdirAll(filepath.Dir(path), generatedDirMode); err != nil {
		return nil, err
	}

	return starlark.None, os.WriteFile(path, []byte(content), generatedFileMode)
}
