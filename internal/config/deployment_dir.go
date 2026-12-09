// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package config

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/exasol/exasol-personal/internal/launcherpaths"
)

// DeploymentDir represents the root of a deployment directory.
//
// It is intentionally a layout-only value object: it knows the canonical paths
// of launcher-owned files and directories, but it does not perform filesystem
// I/O itself. Reading, writing, and existence checks remain in the dedicated
// config helpers for each artifact.
type DeploymentDir struct {
	root string
}

// NewDeploymentDir normalizes a deployment directory path into a stable,
// absolute root path when possible.
func NewDeploymentDir(path string) DeploymentDir {
	root := filepath.Clean(path)
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}

	return DeploymentDir{root: root}
}

func (d DeploymentDir) Root() string {
	return d.root
}

func (d DeploymentDir) PresetDir(name string) string {
	return filepath.Join(d.root, PresetsDirectory, filepath.FromSlash(name))
}

func (d DeploymentDir) FilesDir() string {
	return filepath.Join(d.root, MergedFilesDirectory)
}

func (d DeploymentDir) ConnectionInstructionsPath() string {
	return filepath.Join(d.root, ConnectionInstruction)
}

// NodeDetailsPath returns the canonical path of deployment.json.
func (d DeploymentDir) NodeDetailsPath() string {
	return d.Resolve(nodeDetailsFileName)
}

// ExasolPersonalStatePath returns the canonical path of the launcher state file.
func (d DeploymentDir) ExasolPersonalStatePath() string {
	return d.Resolve(ExasolPersonalStateFileName)
}

// DeploymentVersionMarkerPath returns the canonical path of the plain-text
// deployment version marker.
func (d DeploymentDir) DeploymentVersionMarkerPath() string {
	return d.Resolve(DeploymentVersionMarkerFileName)
}

// SecretsPath returns the canonical path of secrets.json.
func (d DeploymentDir) SecretsPath() string {
	return d.Resolve(secretsFileName)
}

// Resolve interprets pathValue as deployment-owned unless it is already
// absolute, in which case it is preserved unchanged for legacy compatibility.
func (d DeploymentDir) Resolve(pathValue string) string {
	if filepath.IsAbs(pathValue) {
		return pathValue
	}

	return filepath.Join(d.root, pathValue)
}

var shellSafePath = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,~-]+$`)

// CLISelection returns the flag that selects this deployment from any
// working directory, with a leading space, so printed commands stay runnable
// as written. The default deployment needs none.
func (d DeploymentDir) CLISelection() string {
	defaultDir, err := launcherpaths.DefaultDeploymentDirPath()
	if err != nil {
		return deploymentDirSelection(d.root)
	}
	if filepath.Dir(d.root) != filepath.Dir(defaultDir) {
		return deploymentDirSelection(d.root)
	}
	if d.root == defaultDir {
		return ""
	}

	return " -d " + filepath.Base(d.root)
}

func deploymentDirSelection(path string) string {
	if shellSafePath.MatchString(path) {
		return " --deployment-dir " + path
	}

	return " --deployment-dir '" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}
