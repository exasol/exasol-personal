// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/exasol/exasol-personal/internal/sidecar"
	"go.yaml.in/yaml/v3"
)

// Saved definitions carry no secrets, but they decide what runs beside the
// database, so only their owner may edit them.
const (
	sidecarsFileMode      = 0o600
	sidecarsDirectoryMode = 0o750
	sidecarFileExtension  = ".yaml"
)

func (d DeploymentDir) SidecarsPath() string {
	return d.Resolve("sidecars")
}

func (d DeploymentDir) SidecarPath(name string) string {
	return filepath.Join(d.SidecarsPath(), name+sidecarFileExtension)
}

func ReadSidecars(deployment DeploymentDir) (sidecar.Document, error) {
	// Migration keeps an undecodable sidecars.yaml, whose sidecars must not
	// read as removed.
	if _, err := readLegacySidecars(deployment); err != nil {
		return sidecar.Document{}, err
	}
	document := sidecar.Document{
		Sidecars: map[string]sidecar.Definition{}, Invalid: map[string]error{},
	}
	entries, err := os.ReadDir(deployment.SidecarsPath())
	if errors.Is(err, os.ErrNotExist) {
		return document, nil
	}
	if err != nil {
		return sidecar.Document{}, err
	}
	for _, entry := range entries {
		name, isDefinition := strings.CutSuffix(entry.Name(), sidecarFileExtension)
		// Editors and macOS leave hidden files beside the ones users edit.
		if !isDefinition || entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		var definition sidecar.Definition
		data, err := os.ReadFile(deployment.SidecarPath(name))
		if err == nil {
			definition, err = sidecar.ParseDefinition(name, data)
		}
		if err != nil {
			// Reported relative to the deployment, as users edit it.
			document.Invalid[name] = fmt.Errorf("sidecars/%s: %w", entry.Name(), err)

			continue
		}
		document.Sidecars[name] = definition
	}

	return document, nil
}

// WriteSidecar requires the deployment lock across read, mutation, and replacement.
func WriteSidecar(deployment DeploymentDir, name string, definition sidecar.Definition) error {
	definition.Container.Name = ""
	data, err := yaml.Marshal(definition)
	if err != nil {
		return err
	}
	if _, err := sidecar.ParseDefinition(name, data); err != nil {
		return err
	}
	if err := os.MkdirAll(deployment.SidecarsPath(), sidecarsDirectoryMode); err != nil {
		return err
	}

	return WriteFileAtomically(deployment.SidecarPath(name), data, sidecarsFileMode)
}

func RemoveSidecar(deployment DeploymentDir, name string) error {
	err := os.Remove(deployment.SidecarPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	return err
}
