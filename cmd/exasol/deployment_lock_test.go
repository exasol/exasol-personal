// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/launcherpaths"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/version_check"
	"github.com/spf13/cobra"
)

const (
	testInfrastructureManifest = "infrastructure: local\n"
	otherLauncherWait          = 300 * time.Millisecond
)

func TestEveryRunnableCommandDeclaresItsDeploymentLock(t *testing.T) {
	t.Parallel()

	// Given the launcher's command tree
	var undeclared []string

	// When every runnable command is inspected
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		if cmd.Runnable() && !deploymentLockIsDeclared(cmd) {
			undeclared = append(undeclared, cmd.CommandPath())
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(rootCmd)

	// Then each declares shared, exclusive, or no deployment lock
	if len(undeclared) > 0 {
		t.Fatalf("commands without a deployment lock declaration: %v", undeclared)
	}
}

func TestCommandsThatReadDeploymentFilesShareTheDeployment(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"print-connection-instructions"},
		{"slc", "list"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()

			// Given a command that reads files another launcher command rewrites
			cmd, _, err := rootCmd.Find(args)
			if err != nil {
				t.Fatalf("find %v: %v", args, err)
			}

			// When its declared deployment lock is read
			mode, required := declaredDeploymentLockMode(cmd)

			// Then it holds the deployment shared while it reads
			if !required || mode != locking.Shared {
				t.Fatalf("expected %s to declare a shared deployment lock, got %q",
					cmd.CommandPath(), cmd.Annotations[annotationDeploymentLock])
			}
		})
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookHoldsTheDeclaredExclusiveLock(t *testing.T) {
	// Given a command that declares exclusive access to an existing deployment
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(t.TempDir())
	cmd := newLockTestCommand(t, "deploy")
	requireDeploymentLock(cmd, locking.Exclusive)

	// When the pre-run takes its lock
	if err := acquireDeploymentLock(cmd, deployment); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	t.Cleanup(releaseDeploymentLock)

	// Then another launcher's reader is told which command uses the deployment
	err := lockFromOtherLauncher(t, deployment, locking.Shared)
	inUse, ok := errors.AsType[*locking.InUseError](err)
	if !ok {
		t.Fatalf("expected an in-use error, got %v", err)
	}
	if len(inUse.Holders) != 1 || inUse.Holders[0].Command != "exasol deploy" {
		t.Fatalf("expected `exasol deploy` as the holder, got %+v", inUse.Holders)
	}
	if inUse.Holders[0].PID != os.Getpid() {
		t.Fatalf("expected holder process %d, got %d", os.Getpid(), inUse.Holders[0].PID)
	}

	// When the command finishes
	releaseDeploymentLock()

	// Then the other launcher gets the deployment
	if err := lockFromOtherLauncher(t, deployment, locking.Exclusive); err != nil {
		t.Fatalf("expected the deployment to be free, got %v", err)
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookLetsReadersRunTogether(t *testing.T) {
	// Given a command that declares shared access to an existing deployment
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(t.TempDir())
	cmd := newLockTestCommand(t, "shell")
	requireDeploymentLock(cmd, locking.Shared)

	// When the pre-run takes its lock
	if err := acquireDeploymentLock(cmd, deployment); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	t.Cleanup(releaseDeploymentLock)

	// Then another reader runs, and a writer is refused
	if err := lockFromOtherLauncher(t, deployment, locking.Shared); err != nil {
		t.Fatalf("expected a second reader to run, got %v", err)
	}
	if _, ok := errors.AsType[*locking.InUseError](
		lockFromOtherLauncher(t, deployment, locking.Exclusive),
	); !ok {
		t.Fatal("expected a writer to be refused while the reader runs")
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookFailsWhileAnotherLauncherChangesTheDeployment(t *testing.T) {
	// Given another launcher that changes the deployment
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(t.TempDir())
	other := locking.NewOSLocker()
	other.SetCommand("exasol shell")
	handle, err := other.Lock(t.Context(), deployment.Root(), locking.Exclusive)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	t.Cleanup(func() { _ = handle.Release() })
	cmd := newLockTestCommand(t, "info")
	requireDeploymentLock(cmd, locking.Shared)

	// When the pre-run takes its lock
	err = acquireDeploymentLock(cmd, deployment)
	t.Cleanup(releaseDeploymentLock)

	// Then the command fails with an in-use error naming the other command
	if _, ok := errors.AsType[*locking.InUseError](err); !ok {
		t.Fatalf("expected an in-use error, got %v", err)
	}
	if !strings.Contains(err.Error(), "`exasol shell`") {
		t.Fatalf("expected the error to name `exasol shell`, got %q", err)
	}
	if !cmd.SilenceUsage {
		t.Fatal("expected the in-use error to be reported without the usage text")
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookNamesTheUnlockCommandForOlderVersionMarkers(t *testing.T) {
	setTestHome(t, t.TempDir())
	named, err := launcherpaths.NamedDeploymentDirPath("dev")
	if err != nil {
		t.Fatalf("named deployment: %v", err)
	}
	if err := os.MkdirAll(named, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	explicit := filepath.Join(t.TempDir(), "my deployment")
	if err := os.Mkdir(explicit, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for _, testCase := range []struct {
		root   string
		unlock string
	}{
		{named, "`exasol diag unlock -d dev`"},
		{explicit, "`exasol diag unlock --deployment-dir '" + explicit + "'`"},
	} {
		// Given a deployment that an older launcher version locked with a marker
		deployment := config.NewDeploymentDir(testCase.root)
		writeOlderVersionMarker(t, deployment)
		cmd := newLockTestCommand(t, "deploy")
		requireDeploymentLock(cmd, locking.Exclusive)

		// When the pre-run takes its lock
		err := acquireDeploymentLock(cmd, deployment)
		releaseDeploymentLock()

		// Then the error names the marker and the unlock command for that deployment
		if _, ok := errors.AsType[*locking.OlderVersionError](err); !ok {
			t.Fatalf("expected an older-version error, got %v", err)
		}
		if !strings.Contains(err.Error(), testCase.unlock) {
			t.Fatalf("expected the error to name %s, got %q", testCase.unlock, err)
		}
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookSkipsDeclaredCommandsWhileTheDeploymentIsInUse(t *testing.T) {
	setTestHome(t, t.TempDir())
	inUse := config.NewDeploymentDir(t.TempDir())
	other := locking.NewOSLocker()
	other.SetCommand("exasol deploy")
	handle, err := other.Lock(t.Context(), inUse.Root(), locking.Exclusive)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	t.Cleanup(func() { _ = handle.Release() })
	olderVersion := config.NewDeploymentDir(t.TempDir())
	writeOlderVersionMarker(t, olderVersion)
	for _, deployment := range []config.DeploymentDir{inUse, olderVersion} {
		// Given a command that skips a deployment in use, and a deployment in use
		cmd := newLockTestCommand(t, "stop")
		requireDeploymentLock(cmd, locking.Exclusive)
		skipWhileDeploymentInUse(cmd)

		// When the pre-run takes its lock
		err := acquireDeploymentLock(cmd, deployment)
		releaseDeploymentLock()

		// Then the command is skipped instead of failing
		if !errors.Is(err, errSkippedWhileInUse) {
			t.Fatalf("expected the command to be skipped for %s, got %v", deployment.Root(), err)
		}
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookFailsSkippingCommandsWithoutLockSupport(t *testing.T) {
	// Given a command that skips a deployment in use, and a launcher root
	// without a folder that supports locks
	home := t.TempDir()
	setTestHome(t, home)
	locksRoot, err := launcherpaths.LocksRootPath()
	if err != nil {
		t.Fatalf("locks root: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(locksRoot), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(locksRoot, nil, 0o600); err != nil {
		t.Fatalf("block the locks folder: %v", err)
	}
	deployment := config.NewDeploymentDir(t.TempDir())
	cmd := newLockTestCommand(t, "stop")
	requireDeploymentLock(cmd, locking.Exclusive)
	skipWhileDeploymentInUse(cmd)

	// When the pre-run takes its lock
	err = acquireDeploymentLock(cmd, deployment)
	releaseDeploymentLock()

	// Then the command fails
	if err == nil || errors.Is(err, errSkippedWhileInUse) {
		t.Fatalf("expected the command to fail, got %v", err)
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookSkipsCommandsWithoutDeploymentLock(t *testing.T) {
	// Given a command that declares no deployment lock
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(t.TempDir())
	cmd := newLockTestCommand(t, "status")
	requireNoDeploymentLock(cmd)

	// When the pre-run runs
	if err := acquireDeploymentLock(cmd, deployment); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	t.Cleanup(releaseDeploymentLock)

	// Then another launcher can change the deployment
	if err := lockFromOtherLauncher(t, deployment, locking.Exclusive); err != nil {
		t.Fatalf("expected the deployment to be free, got %v", err)
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookRunsWithoutLockOnAMissingDirectory(t *testing.T) {
	// Given a command that declares a lock on a directory that does not exist
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(filepath.Join(t.TempDir(), "missing"))
	cmd := newLockTestCommand(t, "info")
	requireDeploymentLock(cmd, locking.Shared)

	// When the pre-run runs
	err := acquireDeploymentLock(cmd, deployment)
	t.Cleanup(releaseDeploymentLock)

	// Then the command runs and the directory is not created
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if _, statErr := os.Stat(deployment.Root()); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected the directory to stay missing, got %v", statErr)
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookCreatesTheDirectoryBeforeLockingIt(t *testing.T) {
	// Given a command that may create the deployment directory
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(filepath.Join(t.TempDir(), "new"))
	cmd := newLockTestCommand(t, "init")
	requireDeploymentLock(cmd, locking.Exclusive)
	createDeploymentDirBeforeLock(cmd)

	// When the pre-run runs
	if err := acquireDeploymentLock(cmd, deployment); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	t.Cleanup(releaseDeploymentLock)

	// Then the directory exists, is empty, and is held
	entries, err := os.ReadDir(deployment.Root())
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected an empty directory, got %v, %v", entries, err)
	}
	if _, ok := errors.AsType[*locking.InUseError](
		lockFromOtherLauncher(t, deployment, locking.Shared),
	); !ok {
		t.Fatal("expected the new directory to be held")
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestFinishDeploymentCommandRemovesTheEmptyDirectoryAFailedCommandCreated(t *testing.T) {
	// Given a command that created the deployment directory before locking it
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(filepath.Join(t.TempDir(), "new"))
	cmd := newLockTestCommand(t, "init")
	requireDeploymentLock(cmd, locking.Exclusive)
	createDeploymentDirBeforeLock(cmd)
	if err := acquireDeploymentLock(cmd, deployment); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	t.Cleanup(releaseDeploymentLock)

	// When the command fails without writing to the directory
	finishDeploymentCommand(nil, deployment, errors.New("invalid preset"))

	// Then the directory is gone and nobody holds it
	if _, err := os.Stat(deployment.Root()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected the directory to be removed, got %v", err)
	}
	if heldDeploymentLock != nil {
		t.Fatal("expected the lock to be released")
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestFinishDeploymentCommandRemovesTheParentDirectoriesAFailedCommandCreated(t *testing.T) {
	// Given a command that created the deployment directory and two parents
	setTestHome(t, t.TempDir())
	existing := t.TempDir()
	deployment := config.NewDeploymentDir(filepath.Join(existing, "a", "b", "new"))
	cmd := newLockTestCommand(t, "init")
	requireDeploymentLock(cmd, locking.Exclusive)
	createDeploymentDirBeforeLock(cmd)
	if err := acquireDeploymentLock(cmd, deployment); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	t.Cleanup(releaseDeploymentLock)

	// When the command fails without writing to the directories
	finishDeploymentCommand(nil, deployment, errors.New("invalid preset"))

	// Then only the directory that existed before remains
	if _, err := os.Stat(filepath.Join(existing, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected the created parent to be removed, got %v", err)
	}
	if _, err := os.Stat(existing); err != nil {
		t.Fatalf("expected the existing directory to remain, got %v", err)
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestFinishDeploymentCommandKeepsTheDirectoryAnotherLauncherLocked(t *testing.T) {
	// Given a command that created a new deployment directory, and another
	// launcher that locked the directory before this command could
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(filepath.Join(t.TempDir(), "new"))
	cmd := newLockTestCommand(t, "init")
	requireDeploymentLock(cmd, locking.Exclusive)
	createDeploymentDirBeforeLock(cmd)
	if err := createDeploymentDir(deployment); err != nil {
		t.Fatalf("create: %v", err)
	}
	handle, err := locking.NewOSLocker().Lock(t.Context(), deployment.Root(), locking.Exclusive)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	t.Cleanup(func() { _ = handle.Release() })

	// When this command fails to get the lock and finishes
	err = acquireDeploymentLock(cmd, deployment)
	t.Cleanup(releaseDeploymentLock)
	finishDeploymentCommand(nil, deployment, err)

	// Then the directory that the other launcher holds stays
	if _, ok := errors.AsType[*locking.InUseError](err); !ok {
		t.Fatalf("expected an in-use error, got %v", err)
	}
	if _, err := os.Stat(deployment.Root()); err != nil {
		t.Fatalf("expected the directory to stay, got %v", err)
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestDeploymentLockHookCreatesTheDirectoryAgainWhenItIsRemovedWhileWaiting(t *testing.T) {
	// Given another launcher that holds an existing deployment directory, and
	// a command that creates the directory and waits for its lock
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(filepath.Join(t.TempDir(), "existing"))
	if err := os.Mkdir(deployment.Root(), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	handle, err := locking.NewOSLocker().Lock(t.Context(), deployment.Root(), locking.Exclusive)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	cmd := newLockTestCommand(t, "init")
	requireDeploymentLock(cmd, locking.Exclusive)
	createDeploymentDirBeforeLock(cmd)
	acquired := make(chan error, 1)
	go func() { acquired <- acquireDeploymentLock(cmd, deployment) }()
	t.Cleanup(releaseDeploymentLock)
	time.Sleep(otherLauncherWait)

	// When the other launcher removes the directory and releases it
	if err := os.Remove(deployment.Root()); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := handle.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}

	// Then the command holds the recreated directory
	if err := <-acquired; err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if heldDeploymentLock == nil {
		t.Fatal("expected the command to hold the deployment lock")
	}
	if _, ok := errors.AsType[*locking.InUseError](
		lockFromOtherLauncher(t, deployment, locking.Exclusive),
	); !ok {
		t.Fatal("expected the recreated directory to be held")
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestFinishDeploymentCommandKeepsTheDeploymentsRootAFailedCommandCreated(t *testing.T) {
	// Given a named deployment whose deployments root does not exist yet
	setTestHome(t, t.TempDir())
	named, err := launcherpaths.NamedDeploymentDirPath("dev")
	if err != nil {
		t.Fatalf("named deployment: %v", err)
	}
	deployment := config.NewDeploymentDir(named)
	cmd := newLockTestCommand(t, "init")
	requireDeploymentLock(cmd, locking.Exclusive)
	createDeploymentDirBeforeLock(cmd)
	if err := acquireDeploymentLock(cmd, deployment); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	t.Cleanup(releaseDeploymentLock)

	// When the command fails without writing to the directory
	finishDeploymentCommand(nil, deployment, errors.New("invalid preset"))

	// Then the deployment directory is gone and the deployments root stays
	if _, err := os.Stat(deployment.Root()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected the directory to be removed, got %v", err)
	}
	if _, err := os.Stat(filepath.Dir(deployment.Root())); err != nil {
		t.Fatalf("expected the deployments root to stay, got %v", err)
	}
}

//nolint:paralleltest // setTestHome and the held deployment lock change process state.
func TestFinishDeploymentCommandKeepsDirectoriesItMayNotRemove(t *testing.T) {
	setTestHome(t, t.TempDir())
	for _, testCase := range []struct {
		name       string
		existing   bool
		content    bool
		commandErr error
	}{
		{name: "succeeded", commandErr: nil},
		{name: "wrote content", content: true, commandErr: errors.New("failed")},
		{name: "existed before", existing: true, commandErr: errors.New("failed")},
	} {
		// Given a command that may create the deployment directory
		deployment := config.NewDeploymentDir(filepath.Join(t.TempDir(), "new"))
		if testCase.existing {
			if err := os.Mkdir(deployment.Root(), 0o750); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
		}
		cmd := newLockTestCommand(t, "init")
		requireDeploymentLock(cmd, locking.Exclusive)
		createDeploymentDirBeforeLock(cmd)
		if err := acquireDeploymentLock(cmd, deployment); err != nil {
			t.Fatalf("acquire: %v", err)
		}
		if testCase.content {
			if err := os.WriteFile(deployment.Resolve("file"), nil, 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
		}

		// When the command finishes
		finishDeploymentCommand(nil, deployment, testCase.commandErr)

		// Then the directory stays
		if _, err := os.Stat(deployment.Root()); err != nil {
			t.Fatalf("%s: expected the directory to stay, got %v", testCase.name, err)
		}
	}
}

//nolint:paralleltest // setTestHome, the held lock, and silentVersionCheck change process state.
func TestFinishDeploymentCommandReleasesTheLockBeforeTheVersionCheck(t *testing.T) {
	// Given a command that holds a deployment exclusively
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(writeInitializedDeployment(t, testInfrastructureManifest))
	cmd := newLockTestCommand(t, "deploy")
	requireDeploymentLock(cmd, locking.Exclusive)
	if err := acquireDeploymentLock(cmd, deployment); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	t.Cleanup(releaseDeploymentLock)
	t.Cleanup(resetTerminalMessages)
	checked := false
	original := silentVersionCheck
	silentVersionCheck = func(
		context.Context, config.DeploymentDir, string,
	) (version_check.SilentVersionCheckResult, error) {
		checked = true

		return version_check.SilentVersionCheckResult{}, nil
	}
	t.Cleanup(func() { silentVersionCheck = original })

	// When the command finishes successfully
	finishDeploymentCommand(cmd, deployment, nil)

	// Then the version check got the deployment
	if !checked {
		t.Fatal("expected the version check to run after the command's lock was released")
	}
}

//nolint:paralleltest // setTestHome changes process state.
func TestDeploymentStatusReportsOperationInProgressWhileAnotherLauncherChangesIt(t *testing.T) {
	// Given an initialized deployment that another launcher changes
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(writeInitializedDeployment(t, testInfrastructureManifest))
	other := locking.NewOSLocker()
	other.SetCommand("exasol deploy")
	handle, err := other.Lock(t.Context(), deployment.Root(), locking.Exclusive)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	t.Cleanup(func() { _ = handle.Release() })
	ctx, cancel := context.WithTimeout(withTestLocker(t.Context()), otherLauncherWait)
	defer cancel()

	// When the status is read
	status, err := deploymentStatusWithLock(ctx, deployment)
	// Then it reports an operation in progress by that command
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if status.Status != deploy.StatusOperationInProgress {
		t.Fatalf("expected %q, got %q", deploy.StatusOperationInProgress, status.Status)
	}
	if !strings.Contains(status.Message, "`exasol deploy`") {
		t.Fatalf("expected the message to name `exasol deploy`, got %q", status.Message)
	}
	if status.DeploymentDir != deployment.Root() {
		t.Fatalf("expected deployment dir %q, got %q", deployment.Root(), status.DeploymentDir)
	}
}

//nolint:paralleltest // setTestHome changes process state.
func TestDeploymentStatusReportsOlderVersionMarkerAsOperationInProgress(t *testing.T) {
	// Given an initialized deployment that an older launcher version locked
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(writeInitializedDeployment(t, testInfrastructureManifest))
	writeOlderVersionMarker(t, deployment)
	ctx, cancel := context.WithTimeout(withTestLocker(t.Context()), otherLauncherWait)
	defer cancel()

	// When the status is read
	status, err := deploymentStatusWithLock(ctx, deployment)
	// Then it reports an operation in progress naming the unlock command
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if status.Status != deploy.StatusOperationInProgress {
		t.Fatalf("expected %q, got %q", deploy.StatusOperationInProgress, status.Status)
	}
	unlock := "`exasol diag unlock --deployment-dir " + deployment.Root() + "`"
	if !strings.Contains(status.Message, unlock) {
		t.Fatalf("expected the message to name %s, got %q", unlock, status.Message)
	}
}

//nolint:paralleltest // setTestHome changes process state.
func TestDeploymentInfoReportsOperationInProgressWhileAnotherLauncherChangesIt(t *testing.T) {
	// Given an initialized deployment that another launcher changes
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(writeInitializedDeployment(t, testInfrastructureManifest))
	other := locking.NewOSLocker()
	other.SetCommand("exasol deploy")
	handle, err := other.Lock(t.Context(), deployment.Root(), locking.Exclusive)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	t.Cleanup(func() { _ = handle.Release() })
	ctx, cancel := context.WithTimeout(withTestLocker(t.Context()), otherLauncherWait)
	defer cancel()

	// When the deployment information is read
	report, err := deploymentInfoReportWithLock(ctx, deployment)
	// Then it reports only that an operation is in progress
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	expected := deploy.OperationInProgressInfoReport(deployment)
	if !reflect.DeepEqual(report, expected) {
		t.Fatalf("expected %+v, got %+v", expected, report)
	}
}

//nolint:paralleltest // setTestHome changes process state.
func TestDeploymentStatusReportsAMissingDirectoryAsNotInitialized(t *testing.T) {
	// Given a deployment directory that does not exist
	setTestHome(t, t.TempDir())
	deployment := config.NewDeploymentDir(filepath.Join(t.TempDir(), "missing"))

	// When the status is read
	status, err := deploymentStatusWithLock(withTestLocker(t.Context()), deployment)
	// Then it reports a deployment that is not initialized
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if status.Status != deploy.StatusNotInitialized {
		t.Fatalf("expected %q, got %q", deploy.StatusNotInitialized, status.Status)
	}
}

func newLockTestCommand(t *testing.T, name string) *cobra.Command {
	t.Helper()
	root := &cobra.Command{Use: "exasol"}
	cmd := &cobra.Command{Use: name, Run: func(*cobra.Command, []string) {}}
	root.AddCommand(cmd)
	cmd.SetContext(withTestLocker(t.Context()))

	return cmd
}

func lockFromOtherLauncher(
	t *testing.T, deployment config.DeploymentDir, mode locking.Mode,
) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), otherLauncherWait)
	defer cancel()
	handle, err := locking.NewOSLocker().Lock(ctx, deployment.Root(), mode)
	if err != nil {
		return err
	}

	return handle.Release()
}

func writeOlderVersionMarker(t *testing.T, deployment config.DeploymentDir) {
	t.Helper()
	if err := os.WriteFile(deployment.Resolve(".dirmutex.exclusive"), nil, 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}
}
