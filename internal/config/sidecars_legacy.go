// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"go.yaml.in/yaml/v3"
)

// LegacySidecarsPath holds every definition of a deployment created before
// per-sidecar files.
func (d DeploymentDir) LegacySidecarsPath() string {
	return d.Resolve("sidecars.yaml")
}

// MigrateSidecars requires the exclusive deployment lock. Entries that already
// have a file were migrated by an interrupted run, so they keep that file.
// An undecodable sidecars.yaml stays in place for readers to report, so
// commands that ignore sidecars still work.
func MigrateSidecars(deployment DeploymentDir) error {
	data, err := os.ReadFile(deployment.LegacySidecarsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, err := decodeLegacySidecars(data)
	if err != nil {
		return nil //nolint:nilerr // Readers report it.
	}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		_, err := os.Stat(deployment.SidecarPath(name))
		if err == nil {
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(deployment.SidecarsPath(), sidecarsDirectoryMode); err != nil {
			return err
		}
		if err := WriteFileAtomically(
			deployment.SidecarPath(name), entries[name], sidecarsFileMode,
		); err != nil {
			return err
		}
	}

	return os.Remove(deployment.LegacySidecarsPath())
}

func readLegacySidecars(deployment DeploymentDir) (map[string][]byte, error) {
	data, err := os.ReadFile(deployment.LegacySidecarsPath())
	if errors.Is(err, os.ErrNotExist) {
		return map[string][]byte{}, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := decodeLegacySidecars(data)
	if err != nil {
		return nil, fmt.Errorf("sidecars.yaml: %w", err)
	}

	return entries, nil
}

func decodeLegacySidecars(data []byte) (map[string][]byte, error) {
	var document struct {
		Version  int                  `yaml:"version"`
		Sidecars map[string]yaml.Node `yaml:"sidecars"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	if document.Version != 1 || document.Sidecars == nil {
		return nil, errors.New("version must be 1 and sidecars must be present")
	}
	entries := make(map[string][]byte, len(document.Sidecars))
	for name, entry := range document.Sidecars {
		// The key becomes a file name, so it must stay inside the directory.
		if name != filepath.Base(name) || !filepath.IsLocal(name) {
			return nil, fmt.Errorf("sidecars.%s: not a valid sidecar name", name)
		}
		data, err := yaml.Marshal(&entry)
		if err != nil {
			return nil, err
		}
		entries[name] = data
	}

	return entries, nil
}
