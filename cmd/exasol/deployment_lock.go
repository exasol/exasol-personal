// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/launcherpaths"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/util"
	"github.com/spf13/cobra"
)

const (
	annotationDeploymentLock       = "exasol.deploymentLock"
	annotationCreatesDeploymentDir = "exasol.createsDeploymentDir"
	annotationSkipsWhileInUse      = "exasol.skipsWhileDeploymentInUse"

	deploymentLockShared    = "shared"
	deploymentLockExclusive = "exclusive"
	deploymentLockNone      = "none"

	unlockDeploymentCommand = "exasol diag unlock"

	// createDeploymentDirAttempts bounds how often a command that creates the
	// deployment directory creates it again after another launcher removed it.
	createDeploymentDirAttempts = 3
)

// errSkippedWhileInUse ends a command that declared it skips a deployment
// that another launcher command uses; Execute reports it as success.
var errSkippedWhileInUse = errors.New("skipped because the deployment is in use")

var (
	// heldDeploymentLock is the lock the root pre-run took for the running
	// command; Execute releases it when the command returns.
	heldDeploymentLock *locking.Handle
	// createdDeploymentDirs are the directories the root pre-run created for
	// the running command, the deployment directory first.
	createdDeploymentDirs []string
)

// requireDeploymentLock declares that a command holds the selected deployment
// in mode for its whole run. The deployment operations it calls take no locks
// of their own.
func requireDeploymentLock(cmd *cobra.Command, mode locking.Mode) {
	value := deploymentLockShared
	if mode == locking.Exclusive {
		value = deploymentLockExclusive
	}
	setDeploymentLockAnnotation(cmd, value)
}

// requireNoDeploymentLock declares that a command takes no lock on the
// selected deployment for its run, because it does not use one or locks
// deployments itself.
func requireNoDeploymentLock(cmd *cobra.Command) {
	setDeploymentLockAnnotation(cmd, deploymentLockNone)
}

// createDeploymentDirBeforeLock declares that a command may create the
// selected deployment directory, so the pre-run creates it before locking it.
func createDeploymentDirBeforeLock(cmd *cobra.Command) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[annotationCreatesDeploymentDir] = annotationEnabledValue
}

// skipWhileDeploymentInUse declares that a command leaves a deployment that
// another launcher command uses unchanged and succeeds with a warning, so
// scripts that call it keep their outcome.
func skipWhileDeploymentInUse(cmd *cobra.Command) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[annotationSkipsWhileInUse] = annotationEnabledValue
}

func setDeploymentLockAnnotation(cmd *cobra.Command, value string) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[annotationDeploymentLock] = value
}

func deploymentLockIsDeclared(cmd *cobra.Command) bool {
	switch cmd.Annotations[annotationDeploymentLock] {
	case deploymentLockShared, deploymentLockExclusive, deploymentLockNone:
		return true
	default:
		return false
	}
}

func declaredDeploymentLockMode(cmd *cobra.Command) (locking.Mode, bool) {
	switch cmd.Annotations[annotationDeploymentLock] {
	case deploymentLockShared:
		return locking.Shared, true
	case deploymentLockExclusive:
		return locking.Exclusive, true
	default:
		return 0, false
	}
}

func deploymentDirIsCreatedBeforeLock(cmd *cobra.Command) bool {
	return cmd.Annotations[annotationCreatesDeploymentDir] == annotationEnabledValue
}

func skipsWhileDeploymentInUse(cmd *cobra.Command) bool {
	return cmd.Annotations[annotationSkipsWhileInUse] == annotationEnabledValue
}

// unlockDeploymentOption names the unlock command with the option that
// selects deployment, so the command in a lock error runs as written.
func unlockDeploymentOption(deployment config.DeploymentDir) locking.Option {
	return locking.UnlockCommand(unlockDeploymentCommand + deployment.CLISelection())
}

// acquireDeploymentLock names cmd as the holder of the locks it takes and
// takes the lock that cmd declares on the selected deployment. A directory
// that does not exist has nothing to coordinate, so the command runs without
// the lock and reports the missing directory itself. A command that creates
// the directory creates it again if it disappears while the command waits.
func acquireDeploymentLock(cmd *cobra.Command, deployment config.DeploymentDir) error {
	locker := locking.FromContext(cmd.Context())
	locker.SetCommand(cmd.CommandPath())
	mode, required := declaredDeploymentLockMode(cmd)
	if !required {
		return nil
	}

	handle, err := lockDeployment(cmd, deployment, locker, mode)
	if err != nil {
		cmd.SilenceUsage = true
	}
	if _, missing := errors.AsType[*locking.MissingDirectoryError](err); missing {
		if deploymentDirIsCreatedBeforeLock(cmd) {
			return fmt.Errorf(
				"%w; another launcher command removed it while this command waited",
				err,
			)
		}
		slog.Debug("deployment directory does not exist; running without its lock",
			"deployment_dir", deployment.Root())

		return nil
	}
	if deploymentIsInUse(err) && skipsWhileDeploymentInUse(cmd) {
		slog.Warn(err.Error())

		return errSkippedWhileInUse
	}
	if err != nil {
		return err
	}
	heldDeploymentLock = handle
	if mode == locking.Exclusive {
		return config.MigrateSidecars(deployment)
	}

	return nil
}

func lockDeployment(
	cmd *cobra.Command, deployment config.DeploymentDir, locker locking.Locker, mode locking.Mode,
) (*locking.Handle, error) {
	lock := func() (*locking.Handle, error) {
		return locker.Lock(
			cmd.Context(),
			deployment.Root(),
			mode,
			unlockDeploymentOption(deployment),
		)
	}
	if !deploymentDirIsCreatedBeforeLock(cmd) {
		return lock()
	}

	var err error
	for range createDeploymentDirAttempts {
		if err = createDeploymentDir(deployment); err != nil {
			return nil, err
		}
		var handle *locking.Handle
		handle, err = lock()
		if _, missing := errors.AsType[*locking.MissingDirectoryError](err); !missing {
			return handle, err
		}
	}

	return nil, err
}

// createDeploymentDir creates the deployment directory and records the
// directories it created. It never records the launcher's deployments root or
// its ancestors, which other deployments share.
func createDeploymentDir(deployment config.DeploymentDir) error {
	deploymentsRoot, err := launcherpaths.DeploymentsRootPath()
	if err != nil {
		return err
	}
	var missing []string
	for dir := deployment.Root(); !containsPath(dir, deploymentsRoot); dir = filepath.Dir(dir) {
		exists, err := pathExists(dir)
		if err != nil {
			return err
		}
		if exists || filepath.Dir(dir) == dir {
			break
		}
		missing = append(missing, dir)
	}
	if err := util.EnsureDir(deployment.Root()); err != nil {
		return err
	}
	createdDeploymentDirs = mergeCreatedDirs(createdDeploymentDirs, missing)

	return nil
}

// mergeCreatedDirs keeps the ancestors of one deployment directory that any
// attempt created, deepest first.
func mergeCreatedDirs(recorded, created []string) []string {
	merged := slices.Concat(recorded, created)
	slices.SortFunc(merged, func(a, b string) int { return len(b) - len(a) })

	return slices.Compact(merged)
}

func containsPath(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)

	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// removeCreatedDeploymentDir removes the directories that the pre-run
// created if the command left them empty. Removing them while the lock is
// held keeps a waiting launcher from using the directory in between; without
// the lock, the directory may belong to the launcher that holds it.
func removeCreatedDeploymentDir() {
	dirs := createdDeploymentDirs
	createdDeploymentDirs = nil
	if heldDeploymentLock == nil {
		return
	}
	for _, dir := range dirs {
		if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Debug("kept a directory the command created",
				"dir", dir, "error", err.Error())

			return
		}
	}
}

func releaseDeploymentLock() {
	handle := heldDeploymentLock
	heldDeploymentLock = nil
	if handle == nil {
		return
	}
	if err := handle.Release(); err != nil {
		slog.Warn("failed to release the deployment lock", "error", err.Error())
	}
}

// readDeploymentShared runs read while holding the deployment shared. It
// reads a directory that does not exist without the lock, and returns the
// in-use error without reading a deployment that another launcher command
// changes.
func readDeploymentShared(
	ctx context.Context,
	deployment config.DeploymentDir,
	read func() error,
) error {
	err := locking.With(
		ctx, deployment.Root(), locking.Shared, read, unlockDeploymentOption(deployment),
	)
	if _, missing := errors.AsType[*locking.MissingDirectoryError](err); missing {
		return read()
	}

	return err
}

// deploymentStatusWithLock reports a deployment that another launcher command
// uses as an operation in progress instead of failing.
func deploymentStatusWithLock(
	ctx context.Context,
	deployment config.DeploymentDir,
) (*deploy.StatusOutput, error) {
	var status *deploy.StatusOutput
	err := readDeploymentShared(ctx, deployment, func() error {
		var statusErr error
		status, statusErr = deploy.Status(ctx, deployment)

		return statusErr
	})
	if deploymentIsInUse(err) {
		return &deploy.StatusOutput{
			DeploymentDir: deployment.Root(),
			Status:        deploy.StatusOperationInProgress,
			Message:       err.Error(),
		}, nil
	}
	if err != nil {
		return nil, err
	}

	return status, nil
}

// deploymentInfoReportWithLock reports a deployment that another launcher
// command uses as an operation in progress instead of failing.
func deploymentInfoReportWithLock(
	ctx context.Context,
	deployment config.DeploymentDir,
) (*deploy.DeploymentInfoReport, error) {
	var report *deploy.DeploymentInfoReport
	err := readDeploymentShared(ctx, deployment, func() error {
		var reportErr error
		report, reportErr = deploy.GetDeploymentInfoReport(ctx, deployment)

		return reportErr
	})
	if deploymentIsInUse(err) {
		return deploy.OperationInProgressInfoReport(deployment), nil
	}
	if err != nil {
		return nil, err
	}

	return report, nil
}

func deploymentIsInUse(err error) bool {
	if _, inUse := errors.AsType[*locking.InUseError](err); inUse {
		return true
	}
	_, olderVersion := errors.AsType[*locking.OlderVersionError](err)

	return olderVersion
}
