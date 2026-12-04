// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	FilesDirname = "files"
	// Merged files are copied to nodes and are not secret.
	filesDirMode fs.FileMode = 0o755
)

// MergeFiles replaces target with the `files/` directories of presetDirs,
// copied in order, so a later preset's file replaces an earlier one at the
// same path. Rebuilding target drops files that no preset ships anymore.
func MergeFiles(target string, presetDirs []string) error {
	staging, err := os.MkdirTemp(filepath.Dir(target), "."+FilesDirname+"-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()

	for _, dir := range presetDirs {
		source := filepath.Join(dir, FilesDirname)
		if _, err := os.Stat(source); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := overlay(source, staging); err != nil {
			return err
		}
	}

	if err := os.Chmod(staging, filesDirMode); err != nil {
		return err
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}

	return os.Rename(staging, target)
}

func overlay(source, target string) error {
	sourceRoot, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer func() { _ = sourceRoot.Close() }()
	targetRoot, err := os.OpenRoot(target)
	if err != nil {
		return err
	}
	defer func() { _ = targetRoot.Close() }()

	return fs.WalkDir(sourceRoot.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return targetRoot.MkdirAll(path, filesDirMode)
		}

		info, err := sourceRoot.Stat(path)
		if err != nil {
			return err
		}
		content, err := sourceRoot.ReadFile(path)
		if err != nil {
			return err
		}
		if err := targetRoot.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}

		return targetRoot.WriteFile(path, content, info.Mode().Perm())
	})
}
