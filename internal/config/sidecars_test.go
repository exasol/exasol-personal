// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package config_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/sidecar"
	"github.com/stretchr/testify/require"
)

var exampleSidecar = sidecar.Definition{Container: sidecar.Container{Image: "caddy:2"}}

func writeSidecarFile(t *testing.T, deployment config.DeploymentDir, file, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(deployment.SidecarsPath(), 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(deployment.SidecarsPath(), file), []byte(content), 0o600,
	))
}

func TestSidecarsMissingDirectoryIsEmpty(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	// When
	document, err := config.ReadSidecars(deployment)
	// Then
	require.NoError(t, err)
	require.Empty(t, document.Sidecars)
	require.Empty(t, document.Invalid)
}

func TestSidecarIsSavedInItsOwnFile(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	// When
	require.NoError(t, config.WriteSidecar(deployment, "example", exampleSidecar))
	// Then
	data, err := os.ReadFile(filepath.Join(deployment.SidecarsPath(), "example.yaml"))
	require.NoError(t, err)
	require.Equal(t, "container:\n    image: caddy:2\n", string(data))
	document, err := config.ReadSidecars(deployment)
	require.NoError(t, err)
	require.Equal(t, "example", document.Sidecars["example"].Container.Name)
}

func TestSidecarInvalidWritePreservesSavedFile(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	require.NoError(t, config.WriteSidecar(deployment, "example", exampleSidecar))
	before, err := os.ReadFile(deployment.SidecarPath("example"))
	require.NoError(t, err)
	// When
	writeErr := config.WriteSidecar(deployment, "example", sidecar.Definition{})
	// Then
	require.Error(t, writeErr)
	after, err := os.ReadFile(deployment.SidecarPath("example"))
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))
}

func TestSidecarInvalidFileAffectsOnlyItsOwnSidecar(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	require.NoError(t, config.WriteSidecar(deployment, "example", exampleSidecar))
	writeSidecarFile(t, deployment, "broken.yaml",
		"container:\n  image: caddy:2\n  restartPolicy: Sometimes\n")
	// When
	document, err := config.ReadSidecars(deployment)
	// Then
	require.NoError(t, err)
	require.Equal(t, []string{"example"}, document.Names())
	require.ErrorContains(t, document.Invalid["broken"],
		"sidecars/broken.yaml: container.restartPolicy")
}

func TestSidecarTruncatedFileIsInvalid(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeSidecarFile(t, deployment, "example.yaml", "")
	// When
	document, err := config.ReadSidecars(deployment)
	// Then
	require.NoError(t, err)
	require.ErrorContains(t, document.Invalid["example"], "sidecars/example.yaml")
}

func TestSidecarFilesThatAreHiddenOrNotYAMLAreIgnored(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeSidecarFile(t, deployment, "example.yaml~", "invalid")
	writeSidecarFile(t, deployment, "example.yml", "invalid")
	writeSidecarFile(t, deployment, "._example.yaml", "invalid")
	// When
	document, err := config.ReadSidecars(deployment)
	// Then
	require.NoError(t, err)
	require.Empty(t, document.Sidecars)
	require.Empty(t, document.Invalid)
}

func TestSidecarRemovalDeletesItsFile(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	require.NoError(t, config.WriteSidecar(deployment, "example", exampleSidecar))
	// When
	require.NoError(t, config.RemoveSidecar(deployment, "example"))
	// Then
	require.NoFileExists(t, deployment.SidecarPath("example"))
	require.NoError(t, config.RemoveSidecar(deployment, "example"))
}

func TestSidecarsAreOwnerReadableOnly(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not report POSIX permissions")
	}
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeSidecarFile(t, deployment, "example.yaml", "")
	//nolint:gosec // The loose mode is the precondition this test tightens.
	require.NoError(t, os.Chmod(deployment.SidecarPath("example"), 0o644))
	// When
	require.NoError(t, config.WriteSidecar(deployment, "example", exampleSidecar))
	// Then
	file, err := os.Stat(deployment.SidecarPath("example"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), file.Mode().Perm())
}
