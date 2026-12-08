// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

var (
	nfsFilesystem   = filesystem{name: "nfs"}
	tmpfsFilesystem = filesystem{name: tmpfsName, local: true}
)

// withRuntimeDir creates the user's runtime directory on tmpfs below the
// test system's runtime base.
func withRuntimeDir(t *testing.T, sys *system) string {
	t.Helper()

	runtimeDir := filepath.Join(sys.runtimeBase, strconv.Itoa(sys.uid))
	require.NoError(t, os.Mkdir(runtimeDir, 0o700))
	withFilesystems(sys, map[string]filesystem{runtimeDir: tmpfsFilesystem})

	return runtimeDir
}

func withNetworkDurableRoot(sys *system, root string, rootFS filesystem) {
	withFilesystems(sys, map[string]filesystem{filepath.Dir(filepath.Dir(root)): rootFS})
}

func TestSelectFolder_LocalDurableRootHoldsTheLocks(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	root := locksRoot(t, sys)
	_, err := os.Stat(filepath.Dir(root))
	require.ErrorIs(t, err, os.ErrNotExist)

	// When
	mustLock(t, lockerFor(sys), t.TempDir(), Exclusive)

	// Then
	files := lockFiles(t, root)
	require.Len(t, files, 1)
	info, err := os.Stat(files[0])
	require.NoError(t, err)
	require.Zero(t, info.Mode()&os.ModeSticky)
}

func TestSelectFolder_OtherDurableRootUsesTheRuntimeDirectory(t *testing.T) {
	t.Parallel()

	for name, rootFS := range map[string]filesystem{
		"network file system": nfsFilesystem,
		"unknown file system": linuxFilesystem(0x1234),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			sys := newTestSystem(t)
			root := locksRoot(t, sys)
			withNetworkDurableRoot(sys, root, rootFS)
			runtimeDir := withRuntimeDir(t, sys)
			runtimeLocks := filepath.Join(runtimeDir, "exasol", "launcher", "locks")

			// When
			mustLock(t, lockerFor(sys), t.TempDir(), Exclusive)

			// Then
			require.NoDirExists(t, root)
			files := append(lockFiles(t, runtimeLocks), holderFiles(t, runtimeLocks)...)
			require.Len(t, files, 2)
			for _, file := range files {
				info, err := os.Stat(file)
				require.NoError(t, err)
				require.NotZero(t, info.Mode()&os.ModeSticky, file)
			}
		})
	}
}

func TestSelectFolder_RejectsUnusableRuntimeDirectory(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		prepare func(t *testing.T, sys *system, runtimeDir string)
		reason  string
	}{
		"missing": {
			prepare: func(*testing.T, *system, string) {},
			reason:  "does not exist",
		},
		"a file": {
			prepare: func(t *testing.T, _ *system, runtimeDir string) {
				t.Helper()
				require.NoError(t, os.WriteFile(runtimeDir, nil, 0o600))
			},
			reason: "is not a directory",
		},
		"a symbolic link": {
			prepare: func(t *testing.T, sys *system, runtimeDir string) {
				t.Helper()
				target := t.TempDir()
				withFilesystems(sys, map[string]filesystem{target: tmpfsFilesystem})
				require.NoError(t, os.Symlink(target, runtimeDir))
			},
			reason: "is not a directory",
		},
		"owned by another user": {
			prepare: func(t *testing.T, sys *system, _ string) {
				t.Helper()
				sys.uid++
				runtimeDir := filepath.Join(sys.runtimeBase, strconv.Itoa(sys.uid))
				require.NoError(t, os.Mkdir(runtimeDir, 0o700))
				withFilesystems(sys, map[string]filesystem{runtimeDir: tmpfsFilesystem})
			},
			reason: "is not owned by user",
		},
		"accessible to others": {
			prepare: func(t *testing.T, sys *system, runtimeDir string) {
				t.Helper()
				require.NoError(t, os.Mkdir(runtimeDir, 0o700))
				require.NoError(t, os.Chmod(runtimeDir, 0o755)) //nolint:gosec // Mode under test.
				withFilesystems(sys, map[string]filesystem{runtimeDir: tmpfsFilesystem})
			},
			reason: "has mode 0755",
		},
		"not on tmpfs": {
			prepare: func(t *testing.T, _ *system, runtimeDir string) {
				t.Helper()
				require.NoError(t, os.Mkdir(runtimeDir, 0o700))
			},
			reason: "is not on tmpfs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			sys := newTestSystem(t)
			root := locksRoot(t, sys)
			withNetworkDurableRoot(sys, root, nfsFilesystem)
			runtimeDir := filepath.Join(sys.runtimeBase, strconv.Itoa(sys.uid))
			test.prepare(t, sys, runtimeDir)
			dir := t.TempDir()

			// When
			_, err := lockerFor(sys).Lock(t.Context(), dir, Shared)

			// Then
			unsupported, ok := errors.AsType[*NoLockSupportError](err)
			require.True(t, ok, err)
			require.Equal(t, dir, unsupported.Path)
			require.Contains(t, err.Error(), test.reason)
			require.NotContains(t, err.Error(), "lstat")
			require.Contains(t, err.Error(), "--no-lock")
			require.NoDirExists(t, root)
			require.NoDirExists(t, filepath.Join(runtimeDir, "exasol"))
		})
	}
}

func TestSelectFolder_OnlyLinuxFallsBackToTheRuntimeDirectory(t *testing.T) {
	t.Parallel()

	for _, goos := range []string{"darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			t.Parallel()

			// Given
			sys := newTestSystem(t)
			sys.goos = goos
			withNetworkDurableRoot(sys, locksRoot(t, sys), nfsFilesystem)
			withRuntimeDir(t, sys)

			// When
			_, err := lockerFor(sys).Lock(t.Context(), t.TempDir(), Shared)

			// Then
			require.ErrorAs(t, err, new(*NoLockSupportError))
		})
	}
}

func TestLockName_LocalDirectoryFollowsRename(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := filepath.Join(t.TempDir(), "deployment")
	require.NoError(t, os.Mkdir(dir, 0o700))
	mustLock(t, lockerFor(sys), dir, Exclusive)
	renamed := dir + "-renamed"

	// When
	require.NoError(t, os.Rename(dir, renamed))
	_, err := lockerFor(sys).Lock(shortContext(t), renamed, Shared)

	// Then
	require.ErrorAs(t, err, new(*InUseError))
	stat := statT(t, renamed)
	require.Equal(t, []string{
		filepath.Join(locksRoot(t, sys), fmt.Sprintf("id-%x-%x.lock", stat.Dev, stat.Ino)),
	}, lockFiles(t, locksRoot(t, sys)))
}

func TestLockName_OtherDirectoryIsNamedAfterItsPath(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	parent := t.TempDir()
	withFilesystems(sys, map[string]filesystem{parent: nfsFilesystem})
	dir := filepath.Join(parent, "deployment")
	require.NoError(t, os.Mkdir(dir, 0o700))
	mustLock(t, lockerFor(sys), dir, Exclusive)
	renamed := dir + "-renamed"

	// When
	require.NoError(t, os.Rename(dir, renamed))
	handle, err := lockerFor(sys).Lock(shortContext(t), renamed, Exclusive)

	// Then
	require.NoError(t, err)
	require.NoError(t, handle.Release())
	files := lockFiles(t, locksRoot(t, sys))
	require.Len(t, files, 2)
	for _, file := range files {
		require.Regexp(t, `^path-[0-9a-f]{32}\.lock$`, filepath.Base(file))
	}
}

func TestLock_MovingToKeepsAPathNamedLockAfterTheRename(t *testing.T) {
	t.Parallel()

	// Given a directory with a path-named lock file, held while it moves
	sys := newTestSystem(t)
	parent := t.TempDir()
	withFilesystems(sys, map[string]filesystem{parent: nfsFilesystem})
	dir := filepath.Join(parent, "legacy", "deployment")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	destination := filepath.Join(parent, "new", "deployment")
	mover := lockerFor(sys)
	mover.SetCommand("exasol")
	handle, err := mover.Lock(t.Context(), dir, Exclusive, MovingTo(destination))
	require.NoError(t, err)

	// When the directory has moved
	require.NoError(t, os.MkdirAll(filepath.Dir(destination), 0o700))
	require.NoError(t, os.Rename(dir, destination))
	_, inUseErr := lockerFor(sys).Lock(shortContext(t), destination, Shared)
	require.NoError(t, handle.Release())

	// Then the lock excluded others at the new path until its release
	inUse, ok := errors.AsType[*InUseError](inUseErr)
	require.True(t, ok, inUseErr)
	require.Len(t, inUse.Holders, 1)
	require.Equal(t, "exasol", inUse.Holders[0].Command)
	mustLock(t, lockerFor(sys), destination, Exclusive)
}

func TestLock_MovingToLeavesNoLockFileForADirectoryThatDidNotMove(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	parent := t.TempDir()
	withFilesystems(sys, map[string]filesystem{parent: nfsFilesystem})
	dir := filepath.Join(parent, "deployment")
	require.NoError(t, os.Mkdir(dir, 0o700))
	handle, err := lockerFor(sys).Lock(
		t.Context(), dir, Exclusive, MovingTo(filepath.Join(parent, "new", "deployment")),
	)
	require.NoError(t, err)
	require.Len(t, lockFiles(t, locksRoot(t, sys)), 2)

	// When
	require.NoError(t, handle.Release())

	// Then only the lock file of the existing directory remains
	require.Len(t, lockFiles(t, locksRoot(t, sys)), 1)
	require.Empty(t, holderFiles(t, locksRoot(t, sys)))
}

func TestLock_MovingToUsesTheIdentityLockAlone(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := newDir(t)
	destination := dir + "-moved"
	handle, err := lockerFor(sys).Lock(t.Context(), dir, Exclusive, MovingTo(destination))
	require.NoError(t, err)
	t.Cleanup(func() { _ = handle.Release() })

	// When
	require.NoError(t, os.Rename(dir, destination))
	_, inUseErr := lockerFor(sys).Lock(shortContext(t), destination, Shared)

	// Then
	require.ErrorAs(t, inUseErr, new(*InUseError))
	require.Len(t, lockFiles(t, locksRoot(t, sys)), 1)
}

// windowsIdentity formats the device and inode like a volume serial number
// and file index.
func windowsIdentity(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("unsupported file information")
	}

	return fmt.Sprintf("%08x-%016x", uint32(stat.Dev), stat.Ino), nil //nolint:gosec // Test format.
}

func TestWindowsLayout_LocksByVolumeAndFileIndexBelowTheDurableRoot(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	sys.goos = "windows"
	sys.identity = windowsIdentity
	dir := filepath.Join(t.TempDir(), "deployment")
	require.NoError(t, os.Mkdir(dir, 0o700))
	mustLock(t, lockerFor(sys), dir, Exclusive)
	renamed := dir + "-renamed"

	// When
	require.NoError(t, os.Rename(dir, renamed))
	_, err := lockerFor(sys).Lock(shortContext(t), renamed, Shared)

	// Then
	require.ErrorAs(t, err, new(*InUseError))
	files := lockFiles(t, locksRoot(t, sys))
	require.Len(t, files, 1)
	require.Regexp(t, `^id-[0-9a-f]{8}-[0-9a-f]{16}\.lock$`, filepath.Base(files[0]))
}

func TestWindowsLayout_PathNamesIgnoreCase(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	sys.goos = "windows"
	parent := t.TempDir()
	withFilesystems(sys, map[string]filesystem{parent: {name: "network drive"}})
	upper := filepath.Join(parent, "Deployment")
	lower := filepath.Join(parent, "deployment")
	require.NoError(t, os.Mkdir(upper, 0o700))
	require.NoError(t, os.Mkdir(lower, 0o700))

	// When
	upperName, upperErr := sys.lockName(upper)
	lowerName, lowerErr := sys.lockName(lower)

	// Then
	require.NoError(t, upperErr)
	require.NoError(t, lowerErr)
	require.Equal(t, lowerName, upperName)
}

func statT(t *testing.T, path string) *syscall.Stat_t {
	t.Helper()

	info, err := os.Stat(path)
	require.NoError(t, err)
	stat, ok := info.Sys().(*syscall.Stat_t)
	require.True(t, ok)

	return stat
}
