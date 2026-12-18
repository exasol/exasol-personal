// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	deadPID          = 999_999_999
	helperProcessEnv = "LOCKING_HELPER_LOCKS_ROOT"
)

// deadProcess reports deadPID as ended.
type deadProcess struct {
	platform
}

func (d deadProcess) processStart(pid int) (processStart, error) {
	if pid == deadPID {
		return processStart{}, errProcessNotRunning
	}

	return d.platform.processStart(pid)
}

func withDeadProcess(sys *system) {
	sys.platform = deadProcess{platform: sys.platform}
}

func writeRecords(t *testing.T, lockPath string, records ...holderRecord) {
	t.Helper()

	for _, record := range records {
		_, err := writeHolderRecord(lockPath, record, false)
		require.NoError(t, err)
	}
}

func TestInUseError_ListsRunningHoldersAndPrunesTheOthers(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	withDeadProcess(sys)
	dir := t.TempDir()
	holder := lockerFor(sys)
	holder.SetCommand("exasol shell")
	mustLock(t, holder, dir, Shared)
	lockPath := lockFiles(t, locksRoot(t, sys))[0]
	writeRecords(t, lockPath,
		holderRecord{Command: "exasol deploy", PID: deadPID, StartID: "1"},
		holderRecord{Command: "exasol stop", PID: os.Getpid(), StartID: "earlier process"},
	)
	invalid := holderPrefix(lockPath) + "invalid" + holderFileSuffix
	require.NoError(t, os.WriteFile(invalid, []byte("{"), 0o600))
	require.Len(t, holderFiles(t, locksRoot(t, sys)), 4)

	// When
	_, err := lockerFor(sys).Lock(shortContext(t), dir, Exclusive)

	// Then
	inUse, ok := errors.AsType[*InUseError](err)
	require.True(t, ok, err)
	require.Len(t, inUse.Holders, 1)
	require.Equal(t, "exasol shell", inUse.Holders[0].Command)
	require.Equal(t, os.Getpid(), inUse.Holders[0].PID)
	require.Len(t, holderFiles(t, locksRoot(t, sys)), 1)
}

func TestLock_PrunesRecordsOfEndedHolders(t *testing.T) {
	t.Parallel()

	// Given
	sys := newTestSystem(t)
	withDeadProcess(sys)
	dir := t.TempDir()
	mustLock(t, lockerFor(sys), dir, Shared)
	lockPath := lockFiles(t, locksRoot(t, sys))[0]
	writeRecords(t, lockPath, holderRecord{Command: "exasol deploy", PID: deadPID, StartID: "1"})

	// When
	mustLock(t, lockerFor(sys), dir, Shared)

	// Then
	for _, path := range holderFiles(t, locksRoot(t, sys)) {
		record, err := readHolderRecord(path)
		require.NoError(t, err)
		require.Equal(t, os.Getpid(), record.PID)
	}
	require.Len(t, holderFiles(t, locksRoot(t, sys)), 2)
}

// localRoot uses root as the locks root and puts every existing path on a
// known local file system.
type localRoot struct {
	platform

	root string
}

func (l localRoot) locksRoot() (string, error) {
	return l.root, nil
}

func (localRoot) filesystemOf(path string) (filesystem, error) {
	if _, err := os.Stat(path); err != nil {
		return filesystem{}, err
	}

	return localFilesystem, nil
}

func helperSystem(root string) *system {
	sys := osSystem()
	sys.locksDirSetting = ""
	sys.platform = localRoot{platform: sys.platform, root: root}

	return sys
}

// TestHelperProcess_HoldsAnExclusiveLock locks its working directory when
// run as a helper process.
func TestHelperProcess_HoldsAnExclusiveLock(t *testing.T) {
	t.Parallel()

	root := os.Getenv(helperProcessEnv)
	if root == "" {
		t.Skip("runs only as a helper process")
	}
	locker := lockerFor(helperSystem(root))
	locker.SetCommand("exasol shell")
	_, err := locker.Lock(context.Background(), ".", Exclusive)
	require.NoError(t, err)
	_, _ = os.Stdout.WriteString("locked\n")
	time.Sleep(time.Minute)
}

func TestLock_KilledHolderProcessLeavesTheDirectoryUnlocked(t *testing.T) {
	t.Parallel()

	// Given another process holds the exclusive lock
	root := filepath.Join(t.TempDir(), "locks")
	dir := t.TempDir()
	//nolint:gosec // Re-runs this test binary as the helper process.
	cmd := exec.CommandContext(
		t.Context(), os.Args[0], "-test.run=^TestHelperProcess_HoldsAnExclusiveLock$",
	)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), helperProcessEnv+"="+root)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	scanner := bufio.NewScanner(stdout)
	require.True(t, scanner.Scan(), "helper process did not report its lock")
	require.Equal(t, "locked", scanner.Text())
	locker := lockerFor(helperSystem(root))
	_, err = locker.Lock(shortContext(t), dir, Shared)
	inUse, ok := errors.AsType[*InUseError](err)
	require.True(t, ok, err)
	require.Equal(t, []string{"exasol shell"}, []string{inUse.Holders[0].Command})
	require.Equal(t, cmd.Process.Pid, inUse.Holders[0].PID)

	// When it is killed
	require.NoError(t, cmd.Process.Kill())
	_ = cmd.Wait()

	// Then
	handle, err := locker.Lock(shortContext(t), dir, Exclusive)
	require.NoError(t, err)
	records := holderFiles(t, root)
	require.Len(t, records, 1)
	record, err := readHolderRecord(records[0])
	require.NoError(t, err)
	require.Equal(t, os.Getpid(), record.PID)
	require.NoError(t, handle.Release())
}
