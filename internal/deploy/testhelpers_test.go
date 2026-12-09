// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/exasol/exasol-personal/internal/resource/resourcetest"
)

func testResolverContext(t *testing.T) context.Context {
	t.Helper()

	return resourcetest.NewContext(t)
}

func writeTestFile(t *testing.T, path string, content string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(strings.TrimSpace(content)+"\n"), 0o600); err != nil {
		t.Fatalf("failed to write test file %s: %v", path, err)
	}
}

// writeTestLocalRecord writes the local runtime settings of a deployment. The
// state must also record local runtime use for the deployment to count as local.
func writeTestLocalRecord(t *testing.T, deployment config.DeploymentDir, content string) {
	t.Helper()

	writeTestFile(t, localRecordPath(deployment), content)
}

// writeTestPreset writes a copy of a preset into the deployment directory.
// An empty script leaves the preset without lifecycle functions.
func writeTestPreset(t *testing.T, deployment config.DeploymentDir, name, script string) {
	t.Helper()

	dir := deployment.PresetDir(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create preset dir failed: %v", err)
	}
	writeTestFile(t, filepath.Join(dir, presets.ManifestFilename), "name: Test")
	if script != "" {
		writeTestFile(t, filepath.Join(dir, "preset.star"), script)
	}
}

func newTestInitializedState(presetNames ...string) *config.ExasolPersonalState {
	composed := make([]ComposedPreset, len(presetNames))
	for index, name := range presetNames {
		composed[index] = ComposedPreset{
			Name:     name,
			Manifest: &presets.Manifest{},
			Identity: "name:" + name,
		}
	}

	return newInitializedState(false, "0.0.0", "test-deployment", time.Now().UTC(), composed)
}

// writeContainerEngineRecord creates the deployment's database data, with the
// given record when it is not empty.
func writeContainerEngineRecord(t *testing.T, deployment config.DeploymentDir, record string) {
	t.Helper()

	workDir := filepath.Join(deployment.Resolve("local"), "runtime")
	if err := os.MkdirAll(filepath.Join(workDir, "exa"), 0o750); err != nil {
		t.Fatalf("failed to create database data: %v", err)
	}
	if record == "" {
		return
	}
	writeTestFile(t, filepath.Join(workDir, "container-engine.json"), record)
}
