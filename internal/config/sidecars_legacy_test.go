// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package config_test

import (
	"os"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/stretchr/testify/require"
)

const legacySidecars = `version: 1
sidecars:
  api:
    enabled: false
    container:
      name: api
      image: caddy:2
  web:
    container:
      image: caddy:2
      args: [serve]
`

func writeLegacySidecars(t *testing.T, deployment config.DeploymentDir, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(deployment.LegacySidecarsPath(), []byte(content), 0o600))
}

func readSidecarFile(t *testing.T, deployment config.DeploymentDir, name string) string {
	t.Helper()
	data, err := os.ReadFile(deployment.SidecarPath(name))
	require.NoError(t, err)

	return string(data)
}

func TestSidecarsMigrateEachEntryToItsOwnFile(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeLegacySidecars(t, deployment, legacySidecars)
	// When
	err := config.MigrateSidecars(deployment)
	// Then
	require.NoError(t, err)
	require.NoFileExists(t, deployment.LegacySidecarsPath())
	require.Equal(t,
		"enabled: false\ncontainer:\n    name: api\n    image: caddy:2\n",
		readSidecarFile(t, deployment, "api"))
	require.Equal(t,
		"container:\n    image: caddy:2\n    args: [serve]\n",
		readSidecarFile(t, deployment, "web"))
	info, err := os.Stat(deployment.SidecarPath("web"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestSidecarsUndecodableLegacyFileIsKeptAndReported(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeLegacySidecars(t, deployment, "version: 2\nsidecars: {}\n")
	// When
	migrateErr := config.MigrateSidecars(deployment)
	_, readErr := config.ReadSidecars(deployment)
	// Then
	require.NoError(t, migrateErr)
	require.FileExists(t, deployment.LegacySidecarsPath())
	require.NoDirExists(t, deployment.SidecarsPath())
	require.ErrorContains(t, readErr, "sidecars.yaml")
}

func TestSidecarsMigrationRejectsAKeyOutsideTheDirectory(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeLegacySidecars(t, deployment,
		"version: 1\nsidecars:\n  ../escape:\n    container:\n      image: caddy:2\n")
	// When
	migrateErr := config.MigrateSidecars(deployment)
	_, readErr := config.ReadSidecars(deployment)
	// Then
	require.NoError(t, migrateErr)
	require.FileExists(t, deployment.LegacySidecarsPath())
	require.ErrorContains(t, readErr, "sidecars.yaml: sidecars.../escape")
}
