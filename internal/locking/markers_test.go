// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeMarker(t *testing.T, dir, name string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, nil, 0o600))

	return path
}

func TestLock_ReportsMarkersOfOlderVersions(t *testing.T) {
	t.Parallel()

	for _, name := range []string{".dirmutex.exclusive", ".dirmutex.shared.2"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			dir := t.TempDir()
			marker := writeMarker(t, dir, name)
			sys := newTestSystem(t)

			// When
			_, err := lockerFor(sys).Lock(
				shortContext(t), dir, Shared, UnlockCommand("exasol diag unlock"),
			)

			// Then
			older, ok := errors.AsType[*OlderVersionError](err)
			require.True(t, ok, err)
			require.Equal(t, dir, older.Path)
			require.Equal(t, marker, older.MarkerPath)
			require.Contains(t, err.Error(), "`exasol diag unlock`")
			require.Empty(t, holderFiles(t, locksRoot(t, sys)))
		})
	}
}

func TestClearOlderVersionLocks_RemovesMarkersAndReportsIt(t *testing.T) {
	t.Parallel()

	for name, locker := range map[string]func(*testing.T) Locker{
		"operating system locker": func(t *testing.T) Locker {
			t.Helper()
			return lockerFor(newTestSystem(t))
		},
		"disabled locker": func(*testing.T) Locker { return NewDisabledLocker() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			dir := t.TempDir()
			writeMarker(t, dir, ".dirmutex.shared.1")
			writeMarker(t, dir, "notes.txt")
			subject := locker(t)

			// When
			first, firstErr := subject.ClearOlderVersionLocks(dir)
			second, secondErr := subject.ClearOlderVersionLocks(dir)

			// Then
			require.NoError(t, firstErr)
			require.True(t, first)
			require.NoError(t, secondErr)
			require.False(t, second)
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, entries, 1)
			mustLock(t, subject, dir, Exclusive)
		})
	}
}

func TestClearOlderVersionLocks_RefusesWhileThisVersionHoldsTheLock(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	holder := lockerFor(sys)
	holder.SetCommand("exasol shell")
	mustLock(t, holder, dir, Shared)
	marker := writeMarker(t, dir, ".dirmutex.exclusive")

	// When
	removed, err := lockerFor(sys).ClearOlderVersionLocks(dir)

	// Then
	inUse, ok := errors.AsType[*InUseError](err)
	require.True(t, ok, err)
	require.Equal(t, "exasol shell", inUse.Holders[0].Command)
	require.False(t, removed)
	require.FileExists(t, marker)
}

func TestClearOlderVersionLocks_ReportsMissingDirectory(t *testing.T) {
	t.Parallel()

	// Given
	dir := filepath.Join(t.TempDir(), "missing")

	// When
	_, err := lockerFor(newTestSystem(t)).ClearOlderVersionLocks(dir)

	// Then
	require.ErrorAs(t, err, new(*MissingDirectoryError))
}
