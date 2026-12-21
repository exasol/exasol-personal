// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/filelock"
	"github.com/stretchr/testify/require"
)

const shortWait = 300 * time.Millisecond

var localFilesystem = filesystem{name: "ext4", local: true}

// newTestSystem returns the operating system's functions with a fresh locks
// root and every existing path on a known local file system.
func newTestSystem(t *testing.T) *system {
	t.Helper()

	sys := helperSystem(filepath.Join(t.TempDir(), "launcher", "locks"))
	sys.runtimeBase = t.TempDir()

	return sys
}

// prefixFilesystems reports the file system of the longest matching path
// prefix, and the embedded platform's answer for other paths.
type prefixFilesystems struct {
	platform

	byPrefix map[string]filesystem
}

func (p prefixFilesystems) filesystemOf(path string) (filesystem, error) {
	result, err := p.platform.filesystemOf(path)
	if err != nil {
		return result, err
	}
	longest := ""
	for prefix, prefixFS := range p.byPrefix {
		if (path == prefix || strings.HasPrefix(path, prefix+string(filepath.Separator))) &&
			len(prefix) > len(longest) {
			longest, result = prefix, prefixFS
		}
	}

	return result, nil
}

func withFilesystems(sys *system, byPrefix map[string]filesystem) {
	sys.platform = prefixFilesystems{platform: sys.platform, byPrefix: byPrefix}
}

// refusedLocks is a file system that does not support file locks.
type refusedLocks struct {
	platform
}

func (refusedLocks) tryLock(*os.File, bool) error {
	return filelock.ErrUnsupported
}

// transientOpens fails to open a lock file with a transient error for the
// given number of attempts, or always if failures is negative.
type transientOpens struct {
	platform

	err      error
	failures int
}

func (o *transientOpens) openLockFile(path string) (*os.File, error) {
	if o.failures != 0 {
		if o.failures > 0 {
			o.failures--
		}

		return nil, o.err
	}

	return o.platform.openLockFile(path)
}

func (o *transientOpens) isTransient(err error) bool {
	return errors.Is(err, o.err)
}

func locksRoot(t *testing.T, sys *system) string {
	t.Helper()

	root, err := sys.locksRoot()
	require.NoError(t, err)

	return root
}

func lockFiles(t *testing.T, folder string) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(folder, "*"+lockFileSuffix))
	require.NoError(t, err)

	return matches
}

func holderFiles(t *testing.T, folder string) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(folder, "*"+holderFileSuffix))
	require.NoError(t, err)

	return matches
}

func shortContext(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), shortWait)
	t.Cleanup(cancel)

	return ctx
}

func mustLock(t *testing.T, locker Locker, dir string, mode Mode) *Handle {
	t.Helper()

	handle, err := locker.Lock(t.Context(), dir, mode)
	require.NoError(t, err)
	t.Cleanup(func() { _ = handle.Release() })

	return handle
}

func TestLock_ExclusiveExcludesEveryOtherLock(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	mustLock(t, lockerFor(sys), dir, Exclusive)
	other := lockerFor(sys)

	// When
	_, exclusiveErr := other.Lock(shortContext(t), dir, Exclusive)
	_, sharedErr := other.Lock(shortContext(t), dir, Shared)

	// Then
	require.ErrorAs(t, exclusiveErr, new(*InUseError))
	require.ErrorAs(t, sharedErr, new(*InUseError))
}

func TestLock_SharedLocksCoexistAndExcludeExclusive(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	mustLock(t, lockerFor(sys), dir, Shared)

	// When
	_, sharedErr := lockerFor(sys).Lock(shortContext(t), dir, Shared)
	_, exclusiveErr := lockerFor(sys).Lock(shortContext(t), dir, Exclusive)

	// Then
	require.NoError(t, sharedErr)
	require.ErrorAs(t, exclusiveErr, new(*InUseError))
}

func TestLock_InUseErrorNamesTheHolders(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	for _, command := range []string{"exasol shell", "exasol connect"} {
		holder := lockerFor(sys)
		holder.SetCommand(command)
		mustLock(t, holder, dir, Shared)
	}

	// When
	_, err := lockerFor(sys).Lock(shortContext(t), dir, Exclusive)

	// Then
	inUse, ok := errors.AsType[*InUseError](err)
	require.True(t, ok, err)
	require.Equal(t, dir, inUse.Path)
	require.Len(t, inUse.Holders, 2)
	commands := []string{inUse.Holders[0].Command, inUse.Holders[1].Command}
	require.ElementsMatch(t, []string{"exasol shell", "exasol connect"}, commands)
	for _, holder := range inUse.Holders {
		require.Equal(t, os.Getpid(), holder.PID)
		require.False(t, holder.Started.IsZero())
	}
}

func TestLock_WaitsUntilTheHolderReleases(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	holder := mustLock(t, lockerFor(sys), dir, Exclusive)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	time.AfterFunc(2*retryInterval, func() { _ = holder.Release() })

	// When
	handle, err := lockerFor(sys).Lock(ctx, dir, Exclusive)

	// Then
	require.NoError(t, err)
	require.NoError(t, handle.Release())
}

func TestLock_ReturnsCancellation(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	mustLock(t, lockerFor(sys), dir, Exclusive)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(retryInterval/2, cancel)

	// When
	_, err := lockerFor(sys).Lock(ctx, dir, Exclusive)

	// Then
	require.ErrorIs(t, err, context.Canceled)
}

func TestLock_ReportsMissingDirectory(t *testing.T) {
	t.Parallel()

	// Given
	dir := filepath.Join(t.TempDir(), "missing")

	// When
	_, err := lockerFor(newTestSystem(t)).Lock(t.Context(), dir, Shared)

	// Then
	missing, ok := errors.AsType[*MissingDirectoryError](err)
	require.True(t, ok, err)
	require.Equal(t, dir, missing.Path)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestLock_ReportsFileSystemsThatRefuseLocks(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	sys.platform = refusedLocks{platform: sys.platform}
	dir := t.TempDir()

	// When
	_, err := lockerFor(sys).Lock(t.Context(), dir, Shared)

	// Then
	unsupported, ok := errors.AsType[*NoLockSupportError](err)
	require.True(t, ok, err)
	require.Equal(t, dir, unsupported.Path)
	require.ErrorIs(t, err, filelock.ErrUnsupported)
	require.Contains(t, err.Error(), "--no-lock")
}

func TestLock_RetriesTransientFileErrors(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	opens := &transientOpens{
		platform: sys.platform,
		err:      errors.New("sharing violation"),
		failures: 2,
	}
	sys.platform = opens
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	// When
	handle, err := lockerFor(sys).Lock(ctx, t.TempDir(), Exclusive)

	// Then
	require.NoError(t, err)
	require.NoError(t, handle.Release())
	require.Zero(t, opens.failures)
}

func TestLock_ReportsTransientFileErrorThatPersists(t *testing.T) {
	t.Parallel()

	// Given
	errTransient := errors.New("sharing violation")
	sys := newTestSystem(t)
	sys.platform = &transientOpens{platform: sys.platform, err: errTransient, failures: -1}

	// When
	_, err := lockerFor(sys).Lock(shortContext(t), t.TempDir(), Exclusive)

	// Then
	require.ErrorIs(t, err, errTransient)
}

func TestLocksWithoutWaiting_RetryTransientFileErrors(t *testing.T) {
	t.Parallel()

	for name, call := range map[string]func(Locker, string) error{
		"ClearOlderVersionLocks": func(locker Locker, dir string) error {
			_, err := locker.ClearOlderVersionLocks(dir)
			return err
		},
		"Inspect": func(locker Locker, dir string) error {
			_, err := locker.Inspect(dir)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given a lock file that another process briefly keeps from being opened
			sys := newTestSystem(t)
			opens := &transientOpens{
				platform: sys.platform, err: errors.New("sharing violation"), failures: 2,
			}
			sys.platform = opens

			// When
			err := call(lockerFor(sys), t.TempDir())

			// Then
			require.NoError(t, err)
			require.Zero(t, opens.failures)
		})
	}
}

func TestRelease_RemovesTheHolderRecordAndAllowsTheNextLock(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	handle := mustLock(t, lockerFor(sys), dir, Exclusive)
	require.Len(t, holderFiles(t, locksRoot(t, sys)), 1)

	// When
	require.NoError(t, handle.Release())
	require.NoError(t, handle.Release())

	// Then
	require.Empty(t, holderFiles(t, locksRoot(t, sys)))
	mustLock(t, lockerFor(sys), dir, Exclusive)
}

func TestWith_HoldsTheLockWhileTheFunctionRuns(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	ctx := NewContext(t.Context(), lockerFor(sys))
	errFunction := errors.New("function failed")
	var lockErrInside error

	// When
	err := With(ctx, dir, Exclusive, func() error {
		_, lockErrInside = lockerFor(sys).Lock(shortContext(t), dir, Shared)
		return errFunction
	})

	// Then
	require.ErrorIs(t, err, errFunction)
	require.ErrorAs(t, lockErrInside, new(*InUseError))
	mustLock(t, lockerFor(sys), dir, Exclusive)
}

func TestLock_NotifiesOnceWhenItWaitsForAnotherLauncher(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	holder := mustLock(t, lockerFor(sys), dir, Exclusive)
	notified := make(chan struct{}, 10)
	go func() {
		<-notified
		_ = holder.Release()
	}()

	// When
	handle, err := lockerFor(sys).Lock(
		t.Context(), dir, Exclusive, OnWait(func() { notified <- struct{}{} }),
	)

	// Then
	require.NoError(t, err)
	require.NoError(t, handle.Release())
	require.Empty(t, notified)
}

func TestLock_DoesNotNotifyWithoutWaiting(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	notified := false

	// When
	handle, err := lockerFor(sys).Lock(
		t.Context(), t.TempDir(), Exclusive, OnWait(func() { notified = true }),
	)

	// Then
	require.NoError(t, err)
	require.NoError(t, handle.Release())
	require.False(t, notified)
}

func TestLock_FailsWithoutWaitingWhenAskedNotToWait(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	mustLock(t, lockerFor(sys), dir, Exclusive)
	waited := false

	// When
	_, err := lockerFor(sys).Lock(
		t.Context(), dir, Shared, NoWait(), OnWait(func() { waited = true }),
	)

	// Then
	require.ErrorAs(t, err, new(*InUseError))
	require.False(t, waited)
}

func TestLock_ReportsOlderVersionMarkersWithoutWaitingWhenAskedNotToWait(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	writeMarker(t, dir, ".dirmutex.exclusive")
	waited := false

	// When
	_, err := lockerFor(sys).Lock(
		t.Context(), dir, Exclusive, NoWait(), OnWait(func() { waited = true }),
	)

	// Then
	require.ErrorAs(t, err, new(*OlderVersionError))
	require.False(t, waited)
}

func TestInspect_ReportsAFreeDirectoryWithoutKeepingALock(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()

	// When
	state, err := lockerFor(sys).Inspect(dir)

	// Then
	require.NoError(t, err)
	require.Equal(t, State{}, state)
	require.Empty(t, holderFiles(t, locksRoot(t, sys)))
	mustLock(t, lockerFor(sys), dir, Exclusive)
}

func TestInspect_NamesTheHoldersOfThisVersion(t *testing.T) {
	t.Parallel()

	for _, mode := range []Mode{Shared, Exclusive} {
		// Given
		sys := newTestSystem(t)
		dir := t.TempDir()
		holder := lockerFor(sys)
		holder.SetCommand("exasol cache clean")
		mustLock(t, holder, dir, mode)

		// When
		state, err := lockerFor(sys).Inspect(dir)

		// Then
		require.NoError(t, err)
		require.True(t, state.InUse)
		require.Len(t, state.Holders, 1)
		require.Equal(t, "exasol cache clean", state.Holders[0].Command)
		require.Equal(t, os.Getpid(), state.Holders[0].PID)
	}
}

func TestInspect_ReportsMarkersOfOlderVersions(t *testing.T) {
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
			marker := writeMarker(t, dir, ".dirmutex.shared.1")

			// When
			state, err := locker(t).Inspect(dir)

			// Then
			require.NoError(t, err)
			require.Equal(t, State{MarkerPath: marker}, state)
		})
	}
}

func TestInspect_ReportsMissingDirectory(t *testing.T) {
	t.Parallel()

	// When
	_, err := lockerFor(newTestSystem(t)).Inspect(filepath.Join(t.TempDir(), "missing"))

	// Then
	require.ErrorAs(t, err, new(*MissingDirectoryError))
}

func TestFromContext_PanicsWithoutLocker(t *testing.T) {
	t.Parallel()

	// When / Then
	require.Panics(t, func() { FromContext(t.Context()) })
}

func TestDisabledLocker_NeverWaitsAndNeverLocks(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	dir := t.TempDir()
	mustLock(t, lockerFor(sys), dir, Exclusive)
	filesBefore := lockFiles(t, locksRoot(t, sys))
	ctx := NewContext(t.Context(), NewDisabledLocker())

	// When
	ran := false
	err := With(ctx, dir, Exclusive, func() error {
		ran = true
		return nil
	})

	// Then
	require.NoError(t, err)
	require.True(t, ran)
	require.Equal(t, filesBefore, lockFiles(t, locksRoot(t, sys)))
	mustLock(t, NewDisabledLocker(), filepath.Join(t.TempDir(), "missing"), Shared)
}

func TestErrors_CarryCompleteMessages(t *testing.T) {
	t.Parallel()

	//nolint:gosmopolitan // Holders show start times in the local time zone.
	started := time.Date(2026, 12, 8, 10, 15, 0, 0, time.Local)
	shell := Holder{Command: "exasol shell", PID: 4711, Started: started}
	connect := Holder{Command: "exasol connect", PID: 4712, Started: started}
	for name, test := range map[string]struct {
		err  error
		want string
	}{
		"in use without known holder": {
			err: &InUseError{Path: "/d"},
			want: "/d is in use by another launcher command. " +
				"Wait for it to finish or stop it, then try again.",
		},
		"in use by one holder": {
			err: &InUseError{Path: "/d", Holders: []Holder{shell}},
			want: "/d is in use by `exasol shell` (process 4711, started 2026-12-08 10:15:00). " +
				"Wait for it to finish or stop it, then try again.",
		},
		"in use by several holders": {
			err: &InUseError{Path: "/d", Holders: []Holder{shell, connect}},
			want: "/d is in use by other launcher commands:\n" +
				"  `exasol shell` (process 4711, started 2026-12-08 10:15:00)\n" +
				"  `exasol connect` (process 4712, started 2026-12-08 10:15:00)\n" +
				"Wait for them to finish or stop them, then try again.",
		},
		"older version with unlock command": {
			err: &OlderVersionError{
				Path:          "/d",
				MarkerPath:    "/d/.dirmutex.exclusive",
				UnlockCommand: "exasol diag unlock",
			},
			want: "/d is locked by an older launcher version through /d/.dirmutex.exclusive. " +
				"Wait for that launcher to finish. If no older launcher version is running, " +
				"remove the lock with `exasol diag unlock`.",
		},
		"older version without unlock command": {
			err: &OlderVersionError{Path: "/d", MarkerPath: "/d/.dirmutex.exclusive"},
			want: "/d is locked by an older launcher version through /d/.dirmutex.exclusive. " +
				"Wait for that launcher to finish. If no older launcher version is running, " +
				"remove /d/.dirmutex.exclusive.",
		},
		"no lock support": {
			err: &NoLockSupportError{Path: "/d", Err: errors.New("/home is on nfs")},
			want: "Cannot lock /d because launcher locks need a local folder with file lock " +
				"support: /home is on nfs.\n" +
				"To keep locking, set EXASOL_LAUNCHER_LOCKS_DIR to a folder on a local disk. " +
				"To run without locks, run one launcher command at a time with --no-lock, " +
				"or set EXASOL_LAUNCHER_NO_LOCK=1. See " +
				"https://exasol.github.io/exasol-personal/latest/troubleshooting/" +
				"#deployments-on-a-network-filesystem",
		},
		"no lock support where the locks folder setting is not supported": {
			err: &NoLockSupportError{
				Path: "/d", Err: errors.New("/home is on nfs"), LocksDirUnsupported: true,
			},
			want: "Cannot lock /d because launcher locks need a local folder with file lock " +
				"support: /home is on nfs.\n" +
				"To run without locks, run one launcher command at a time with --no-lock, " +
				"or set EXASOL_LAUNCHER_NO_LOCK=1. See " +
				"https://exasol.github.io/exasol-personal/latest/troubleshooting/" +
				"#deployments-on-a-network-filesystem",
		},
		"locks folder setting on Windows": {
			err: &LocksDirError{Path: `C:\locks`, Unsupported: true},
			want: "EXASOL_LAUNCHER_LOCKS_DIR is not supported on Windows, where the launcher " +
				"keeps its locks in its own folder below %LOCALAPPDATA%. Unset it.",
		},
		"unusable locks folder setting": {
			err: &LocksDirError{Path: "/locks", Reason: "does not exist"},
			want: "EXASOL_LAUNCHER_LOCKS_DIR is set to /locks, which does not exist. " +
				"Set it to an existing folder on a local disk, or unset it.",
		},
		"missing directory": {
			err:  &MissingDirectoryError{Path: "/d"},
			want: "directory /d does not exist",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// When
			message := test.err.Error()

			// Then
			require.Equal(t, test.want, message)
		})
	}
}
