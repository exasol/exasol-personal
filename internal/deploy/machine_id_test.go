// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/stretchr/testify/require"
)

func TestReadOrCreateMachineID_CreatesAndReusesID(t *testing.T) {
	t.Parallel()

	// Given
	path := filepath.Join(t.TempDir(), "launcher", "machine-id")

	// When
	ctx := unlockedContext(t)
	created, createErr := readOrCreateMachineID(ctx, path)
	reused, reuseErr := readOrCreateMachineID(ctx, path)

	// Then
	require.NoError(t, createErr)
	require.NoError(t, reuseErr)
	require.Regexp(t, "^[0-9a-f]{32}$", created)
	require.Equal(t, created, reused)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

//nolint:paralleltest // isolates the home folders for the lock files.
func TestReadOrCreateMachineID_ConcurrentCallersShareID(t *testing.T) {
	// Given
	path := filepath.Join(t.TempDir(), "machine-id")
	const callers = 8
	ids := make([]string, callers)
	var group sync.WaitGroup

	ctx := lockingContext(t)

	// When
	for i := range callers {
		group.Go(func() {
			ids[i], _ = readOrCreateMachineID(ctx, path)
		})
	}
	group.Wait()

	// Then
	stored, err := readMachineID(path)
	require.NoError(t, err)
	for _, id := range ids {
		require.Equal(t, stored, id)
	}
}

func TestReadOrCreateMachineID_KeepsInvalidFile(t *testing.T) {
	t.Parallel()

	// Given
	path := filepath.Join(t.TempDir(), "machine-id")
	require.NoError(t, os.WriteFile(path, []byte("A1B2C3D4E5F60718293A4B5C6D7E8F90\n"), 0o600))

	// When
	id, err := readOrCreateMachineID(unlockedContext(t), path)

	// Then
	require.Error(t, err)
	require.Empty(t, id)
	content, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	require.Equal(t, "A1B2C3D4E5F60718293A4B5C6D7E8F90\n", string(content))
}

func TestLauncherMachineID_EmptyWhenUnavailable(t *testing.T) {
	// Given
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".exasol"), nil, 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "AppData", "Local", "exasol"), 0o750))
	require.NoError(t, os.WriteFile(
		filepath.Join(home, "AppData", "Local", "exasol", "launcher"), nil, 0o600,
	))

	// When
	id := launcherMachineID(unlockedContext(t))

	// Then
	require.Empty(t, id)
}

func unlockedContext(t *testing.T) context.Context {
	t.Helper()

	return locking.NewContext(t.Context(), locking.NewDisabledLocker())
}

func lockingContext(t *testing.T) context.Context {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))

	return locking.NewContext(t.Context(), locking.NewOSLocker())
}
