// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Older launcher versions lock a directory with one of these marker files in
// it. This version reads and removes them but never creates them.
const (
	exclusiveMarkerName = ".dirmutex.exclusive"
	sharedMarkerPrefix  = ".dirmutex.shared."
)

func isMarkerName(name string) bool {
	return name == exclusiveMarkerName || strings.HasPrefix(name, sharedMarkerPrefix)
}

func markerPaths(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &MissingDirectoryError{Path: dir}
	} else if err != nil {
		return nil, err
	}

	var paths []string
	for _, entry := range entries {
		if !entry.IsDir() && isMarkerName(entry.Name()) {
			paths = append(paths, filepath.Join(dir, entry.Name()))
		}
	}

	return paths, nil
}

func removeMarkers(dir string) (bool, error) {
	paths, err := markerPaths(dir)
	if err != nil {
		return false, err
	}

	removed := false
	for _, path := range paths {
		err := os.Remove(path)
		if err == nil {
			removed = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return removed, err
		}
	}

	return removed, nil
}
