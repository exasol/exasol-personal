// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build !windows

package localinstall

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

//nolint:paralleltest // The umask is process-wide.
func TestSidecarVolumeFoldersIgnoreTheUmask(t *testing.T) {
	// Given
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })
	environment := &sidecarEnvironment{}
	runtime := newTestSidecarRuntime(t, environment)
	definition := fileDefinition()
	definition.Volumes[0].Secret.Items[0].Path = "nested/password"
	// When
	err := runtime.Ensure(t.Context(), definition, passwordSecrets("secret"))
	// Then
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o755), environment.mountedMode["/run/exasol-database"])
	require.Equal(t, os.FileMode(0o755), environment.mountedMode["/run/exasol-database/nested"])
	require.Equal(t,
		os.FileMode(0o444), environment.mountedMode["/run/exasol-database/nested/password"],
	)
}
