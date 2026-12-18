// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func newDir(t *testing.T) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "deployment")
	require.NoError(t, os.Mkdir(dir, 0o700))

	return dir
}

// withHookOnce returns a copy of sys that runs hook once, between opening
// and locking the first lock file.
func withHookOnce(sys *system, hook func()) *system {
	hooked := *sys
	hooked.platform = &hookOnce{platform: sys.platform, hook: hook}

	return &hooked
}

type hookOnce struct {
	platform

	once sync.Once
	hook func()
}

func (h *hookOnce) beforeLock(string) {
	h.once.Do(h.hook)
}

func TestLock_RetriesWhenTheDirectoryIsReplacedWhileLocking(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := newDir(t)
	waiter := lockerFor(withHookOnce(sys, func() {
		require.NoError(t, os.Rename(dir, dir+"-old"))
		require.NoError(t, os.Mkdir(dir, 0o700))
		mustLock(t, lockerFor(sys), dir, Exclusive)
	}))

	// When
	_, err := waiter.Lock(shortContext(t), dir, Exclusive)

	// Then
	require.ErrorAs(t, err, new(*InUseError))
}

func TestLock_ReportsTheDirectoryRemovedWhileLocking(t *testing.T) {
	t.Parallel()

	for name, configure := range map[string]func(sys *system, parent string){
		"identity name": func(*system, string) {},
		"path name": func(sys *system, parent string) {
			withFilesystems(sys, map[string]filesystem{parent: {name: "nfs"}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			sys := newTestSystem(t)
			dir := newDir(t)
			configure(sys, filepath.Dir(dir))
			locker := lockerFor(withHookOnce(sys, func() {
				require.NoError(t, os.Remove(dir))
			}))

			// When
			_, err := locker.Lock(shortContext(t), dir, Exclusive)

			// Then
			require.ErrorAs(t, err, new(*MissingDirectoryError))
			require.Empty(t, lockFiles(t, locksRoot(t, sys)))
		})
	}
}

// withReusedIdentity gives every directory the same identity, as when a new
// directory reuses the inode of a removed one.
func withReusedIdentity(sys *system) {
	sys.platform = reusedIdentity{platform: sys.platform}
}

type reusedIdentity struct {
	platform
}

func (reusedIdentity) identity(path string) (string, error) {
	if _, err := os.Stat(path); err != nil {
		return "", err
	}

	return "reused", nil
}

func TestLock_RetriesWhenTheLockFileIsReplacedWhileWaiting(t *testing.T) {
	t.Parallel()

	// Given a holder and a waiter that opened the holder's lock file
	sys := newTestSystem(t)
	withReusedIdentity(sys)
	dir := newDir(t)
	holder := mustLock(t, lockerFor(sys), dir, Exclusive)
	waiter := lockerFor(withHookOnce(sys, func() {
		// When the holder removes the directory and releases, and a new
		// directory with the same identity is locked
		require.NoError(t, os.Remove(dir))
		require.NoError(t, holder.Release())
		require.Empty(t, lockFiles(t, locksRoot(t, sys)))
		require.NoError(t, os.Mkdir(dir, 0o700))
		mustLock(t, lockerFor(sys), dir, Exclusive)
	}))

	// When
	_, err := waiter.Lock(shortContext(t), dir, Exclusive)

	// Then
	require.ErrorAs(t, err, new(*InUseError))
}

func TestLock_KeepsTheLockFileOfAnotherDirectoryWithTheReusedIdentity(t *testing.T) {
	t.Parallel()

	// Given a holder and a waiter that opened the holder's lock file
	sys := newTestSystem(t)
	withReusedIdentity(sys)
	dir := newDir(t)
	other := newDir(t)
	require.NoError(t, os.Remove(other))
	holder := mustLock(t, lockerFor(sys), dir, Exclusive)
	waiter := lockerFor(withHookOnce(sys, func() {
		// When the holder removes the directory and releases, and another
		// directory with the same identity is locked
		require.NoError(t, os.Remove(dir))
		require.NoError(t, holder.Release())
		require.NoError(t, os.Mkdir(other, 0o700))
		mustLock(t, lockerFor(sys), other, Exclusive)
	}))

	// When
	_, err := waiter.Lock(shortContext(t), dir, Exclusive)

	// Then
	require.ErrorAs(t, err, new(*MissingDirectoryError))
	_, otherErr := lockerFor(sys).Lock(shortContext(t), other, Shared)
	require.ErrorAs(t, otherErr, new(*InUseError))
}

func TestRelease_RemovesTheLockFileOfARemovedDirectory(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		mode         Mode
		removeDir    bool
		wantLockFile bool
	}{
		"exclusive of removed directory":  {mode: Exclusive, removeDir: true, wantLockFile: false},
		"exclusive of existing directory": {mode: Exclusive, removeDir: false, wantLockFile: true},
		"shared of removed directory":     {mode: Shared, removeDir: true, wantLockFile: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			sys := newTestSystem(t)
			dir := newDir(t)
			handle := mustLock(t, lockerFor(sys), dir, test.mode)
			if test.removeDir {
				require.NoError(t, os.Remove(dir))
			}

			// When
			require.NoError(t, handle.Release())

			// Then
			require.Equal(t, test.wantLockFile, len(lockFiles(t, locksRoot(t, sys))) == 1)
		})
	}
}
