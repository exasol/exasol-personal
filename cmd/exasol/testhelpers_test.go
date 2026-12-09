// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/exasol/exasol-personal/internal/resource/resourcetest"
)

func testResolverContext(t *testing.T) context.Context {
	t.Helper()

	return resourcetest.NewContext(t)
}

const localPresetManifestForTests = `name: Exasol Local
variables:
  ports:
    type: string
    default: auto
`

// Initialized is the state a deployment returns to after `exasol destroy`.
func writeInitializedLocalDeployment(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	dep := config.NewDeploymentDir(dir)

	if err := os.MkdirAll(dep.PresetDir("local"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(dep.PresetDir("local"), presets.ManifestFilename),
		[]byte(localPresetManifestForTests),
		0o600,
	); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	state := &config.ExasolPersonalState{
		DeploymentId:    "local",
		ClusterIdentity: "local",
		Presets:         []config.DeploymentPreset{{Name: "local", Identity: "name:local"}},
		LocalRuntime:    true,
	}
	if err := state.SetWorkflowState(&config.WorkflowStateInitialized{}); err != nil {
		t.Fatalf("set state: %v", err)
	}
	if err := config.WriteExasolPersonalState(state, dep); err != nil {
		t.Fatalf("write state: %v", err)
	}

	return dir
}
