// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/launcherpaths"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/spf13/cobra"
)

const (
	migrationDirPerm = 0o700
	// Both legacy roots sit two levels below a launcher-owned .exasol
	// directory: .exasol/personal/deployments and .exasol/personal/runtime-artifacts.
	legacyDirDepth = 3
	// Another launcher's migration checks whether each legacy deployment runs,
	// which can query the container engine for a while.
	migrationLockTimeout = 5 * time.Minute
)

var (
	errDestinationExists       = errors.New("migration destination already exists")
	errDeploymentNameCollision = errors.New("a deployment with the same name exists")
)

var legacyDeploymentRunningFn = deploy.LocalDeploymentRunning

// runStartupMigration runs on every start, so an item it warns about and
// keeps at its legacy location moves on a later start. Launchers check the
// legacy items together under the shared migration lock and move them one
// after the other under the exclusive one, so a kept item does not make
// every start wait for the others.
func runStartupMigration(ctx context.Context, out io.Writer) []pathMigrationDeferralError {
	message, err := discardOutdatedCache(ctx)
	reportMigrationStep(out, message, err)
	if !legacyItemsExist() {
		return nil
	}
	notifyWait := onceMigrationWaitNotice(out)
	var checkOutput bytes.Buffer
	var deferred []pathMigrationDeferralError
	movable := false
	err = withMigrationLock(ctx, out, locking.Shared, notifyWait, func() {
		deferred, movable = migrateLegacyItems(ctx, &checkOutput, true)
	})
	if err == nil && !movable {
		_, _ = out.Write(checkOutput.Bytes())

		return deferred
	}
	if err == nil {
		err = withMigrationLock(ctx, out, locking.Exclusive, notifyWait, func() {
			deferred, _ = migrateLegacyItems(ctx, out, false)
		})
	}
	if err != nil {
		warnMigration(out, fmt.Errorf("skipped the migration to the new launcher paths: %w", err))

		return nil
	}

	return deferred
}

func onceMigrationWaitNotice(out io.Writer) func() {
	notified := false

	return func() {
		if !notified {
			notified = true
			_, _ = fmt.Fprintln(out, "Waiting for another launcher to finish migrating "+
				"launcher files to their new locations...")
		}
	}
}

// withMigrationLock runs function under the migration lock and reports only
// a failure to take it; it warns about a failed release.
func withMigrationLock(
	ctx context.Context, out io.Writer, mode locking.Mode, notifyWait func(), function func(),
) error {
	root, err := launcherpaths.DurableRootPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, migrationDirPerm); err != nil {
		return err
	}
	lockCtx, cancel := context.WithTimeout(ctx, migrationLockTimeout)
	defer cancel()
	handle, err := locking.FromContext(ctx).Lock(lockCtx, root, mode, locking.OnWait(notifyWait))
	if err != nil {
		return err
	}
	function()
	if err := handle.Release(); err != nil {
		warnMigration(out, fmt.Errorf("release the migration lock: %w", err))
	}

	return nil
}

// legacyItemsExist only looks, so launchers that start together after the
// migration do not wait for each other.
func legacyItemsExist() bool {
	for _, legacyPath := range []func() (string, error){
		launcherpaths.LegacyResourceConfigFilePath,
		launcherpaths.LegacyCacheRootPath,
		launcherpaths.LegacyHistoryFilePath,
	} {
		path, err := legacyPath()
		if err != nil {
			return true
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	legacyRoot, err := launcherpaths.LegacyDeploymentsRootPath()
	if err != nil {
		return true
	}
	names, err := deploymentNames(legacyRoot)

	return err != nil || len(names) > 0
}

// migrateLegacyItems also reports whether it changed anything. With checkOnly
// it changes nothing and reports whether it would.
func migrateLegacyItems(
	ctx context.Context, out io.Writer, checkOnly bool,
) ([]pathMigrationDeferralError, bool) {
	changed := false
	for _, step := range []func() (string, error){
		moveLegacyFileStep(
			"cache configuration",
			launcherpaths.LegacyResourceConfigFilePath,
			launcherpaths.ResourceConfigFilePath,
			checkOnly,
		),
		func() (string, error) { return deleteLegacyCache(checkOnly) },
		moveLegacyFileStep(
			"SQL history",
			launcherpaths.LegacyHistoryFilePath,
			launcherpaths.HistoryFilePath,
			checkOnly,
		),
	} {
		message, err := step()
		if reportMigrationStep(out, message, err) {
			changed = true
		}
	}
	// A check that already found an item to move leaves the deployments, whose
	// running checks can query the container engine, to the move.
	if checkOnly && changed {
		return nil, true
	}
	deferred, movedDeployment := migrateLegacyDeployments(ctx, out, checkOnly)
	changed = changed || movedDeployment
	// Removal attempts disturb concurrent launchers on Windows, so only a start
	// that moved something out of the legacy directories cleans them up.
	if changed && !checkOnly {
		removeEmptyLegacyDirs()
	}

	return deferred, changed
}

// reportMigrationStep prints a step's message and warns about its error. It
// reports whether the step printed a message.
func reportMigrationStep(out io.Writer, message string, err error) bool {
	if message != "" {
		_, _ = fmt.Fprintln(out, message)
	}
	if err != nil {
		warnMigration(out, err)
	}

	return message != ""
}

func warnMigration(out io.Writer, err error) {
	_, _ = fmt.Fprintf(out, "Warning: %v\n", err)
}

func rawArgsRequestShellCompletion(args []string) bool {
	return len(args) > 0 && slices.Contains(
		[]string{cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd, "completion"},
		args[0],
	)
}

// removeEmptyLegacyDirs removes each empty legacy directory up to its .exasol
// ancestor and ignores failures, so a leftover directory only stays behind.
// It attempts only directories it saw empty, because on Windows a removal
// attempt opens the directory for deletion, which makes a concurrent
// launcher's listing of it fail with a sharing violation. The working
// directory is kept because removing it breaks relative paths and the user's
// shell.
func removeEmptyLegacyDirs() {
	cwd, cwdErr := os.Getwd()
	for _, legacyPath := range []func() (string, error){
		launcherpaths.LegacyDeploymentsRootPath,
		launcherpaths.LegacyCacheRootPath,
	} {
		path, err := legacyPath()
		if err != nil {
			continue
		}
		for range legacyDirDepth {
			if (cwdErr != nil || !isWithin(cwd, path)) && isEmptyDir(path) {
				_ = os.Remove(path)
			}
			path = filepath.Dir(path)
		}
	}
}

func isEmptyDir(path string) bool {
	entries, err := os.ReadDir(path)

	return err == nil && len(entries) == 0
}

// migrateLegacyDeployments also reports whether it moved any deployment.
func migrateLegacyDeployments(
	ctx context.Context, out io.Writer, checkOnly bool,
) ([]pathMigrationDeferralError, bool) {
	legacyRoot, err := launcherpaths.LegacyDeploymentsRootPath()
	if err != nil {
		warnMigration(out, err)

		return nil, false
	}
	names, err := deploymentNames(legacyRoot)
	if err != nil {
		warnMigration(out, err)

		return nil, false
	}
	newRoot, err := launcherpaths.DeploymentsRootPath()
	if err != nil {
		warnMigration(out, err)

		return nil, false
	}

	var warnings []error
	var deferred []pathMigrationDeferralError
	movedAny := false
	for _, name := range names {
		legacyPath := filepath.Join(legacyRoot, name)
		moved, err := migrateLegacyDeployment(
			ctx, legacyPath, filepath.Join(newRoot, name), checkOnly,
		)
		if pending, ok := errors.AsType[*pathMigrationDeferralError](err); ok {
			deferred = append(deferred, *pending)
			if pending.cause != nil {
				warnings = append(
					warnings,
					fmt.Errorf("check deployment %s: %w", legacyPath, pending.cause),
				)
			}
		} else if err != nil && moved {
			warnings = append(warnings, err)
		} else if err != nil {
			warnings = append(
				warnings,
				fmt.Errorf("kept %s at its legacy location: %w", legacyPath, err),
			)
		}
		movedAny = movedAny || moved
	}
	if movedAny {
		_, _ = fmt.Fprintln(out, "Migrated managed deployments to "+newRoot)
	}
	for _, err := range warnings {
		warnMigration(out, err)
	}

	return deferred, movedAny
}

// migrateLegacyDeployment leaves a deployment in use where it is, because
// renaming it under a running database or another launcher process leaves
// that process working against the legacy path. It holds the deployment's
// exclusive lock from the in-use checks through the rename, so no other
// launcher starts using the deployment in between and then loses it. With
// checkOnly it holds the shared lock, so launchers check together, and only
// reports whether it would move the deployment.
func migrateLegacyDeployment(
	ctx context.Context, legacyPath, newPath string, checkOnly bool,
) (bool, error) {
	if collides, err := pathsExist(newPath, legacyPath); err != nil {
		return false, err
	} else if collides {
		return false, fmt.Errorf(
			"%w at %s; rename or remove one of them",
			errDeploymentNameCollision, newPath,
		)
	}

	mode, opts := locking.Exclusive, []locking.Option{
		locking.NoWait(), locking.MovingTo(newPath),
		unlockDeploymentOption(config.NewDeploymentDir(legacyPath)),
	}
	if checkOnly {
		mode, opts = locking.Shared, []locking.Option{locking.NoWait()}
	}
	handle, err := locking.FromContext(ctx).Lock(ctx, legacyPath, mode, opts...)
	if _, missing := errors.AsType[*locking.MissingDirectoryError](err); missing {
		return false, nil
	}
	if _, inUse := errors.AsType[*locking.InUseError](err); inUse {
		return false, &pathMigrationDeferralError{
			legacyPath: legacyPath, newPath: newPath, reason: migrationInUse,
		}
	}
	if _, olderVersion := errors.AsType[*locking.OlderVersionError](err); olderVersion {
		return false, &pathMigrationDeferralError{
			legacyPath: legacyPath, newPath: newPath, reason: migrationLockedByOlderVersion,
		}
	}
	if err != nil {
		return false, err
	}

	moved, err := migrateLockedLegacyDeployment(ctx, legacyPath, newPath, checkOnly)
	if releaseErr := handle.Release(); releaseErr != nil {
		lockedPath := legacyPath
		if moved {
			lockedPath = newPath
		}
		err = errors.Join(err, fmt.Errorf("release the lock on %s: %w", lockedPath, releaseErr))
	}

	return moved, err
}

func migrateLockedLegacyDeployment(
	ctx context.Context, legacyPath, newPath string, checkOnly bool,
) (bool, error) {
	running, err := legacyDeploymentRunningFn(ctx, config.NewDeploymentDir(legacyPath))
	if err != nil || running {
		deferral := &pathMigrationDeferralError{
			legacyPath: legacyPath, newPath: newPath, reason: migrationRunning,
		}
		if err != nil {
			deferral.reason, deferral.cause = migrationStateUnknown, err
		}

		return false, deferral
	}

	if checkOnly {
		return migrationPending(legacyPath, newPath)
	}
	moved, err := migrate(legacyPath, newPath)
	if moved {
		removePathMigrationReminders(newPath)
	}

	return moved, err
}

func deploymentNames(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("list deployments root %s: %w", root, err)
	}

	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}

	return names, nil
}

// pathsExist checks paths in order. A concurrent rename creates its
// destination only after its source is gone, so listing the destination first
// never reports that rename as both paths existing.
func pathsExist(paths ...string) (bool, error) {
	for _, path := range paths {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return false, nil
		} else if err != nil {
			return false, fmt.Errorf("inspect %s: %w", path, err)
		}
	}

	return true, nil
}

// moveLegacyFileStep keeps a file the current launcher already wrote at the new
// path over the legacy one.
func moveLegacyFileStep(
	what string,
	legacyPath, newPath func() (string, error),
	checkOnly bool,
) func() (string, error) {
	return func() (string, error) {
		legacy, err := legacyPath()
		if err != nil {
			return "", err
		}
		destination, err := newPath()
		if err != nil {
			return "", err
		}

		move := migrate
		if checkOnly {
			move = migrationPending
		}
		moved, err := move(legacy, destination)
		if errors.Is(err, errDestinationExists) || (err == nil && !moved) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("migrate %s: %w", what, err)
		}

		return fmt.Sprintf("Migrated %s to %s", what, destination), nil
	}
}

func deleteLegacyCache(checkOnly bool) (string, error) {
	legacyRoot, err := launcherpaths.LegacyCacheRootPath()
	if err != nil {
		return "", err
	}

	exists, err := pathExists(legacyRoot)
	if err != nil || !exists {
		return "", err
	}
	if checkOnly {
		return "Would delete legacy resource cache at " + legacyRoot, nil
	}
	if err := os.RemoveAll(legacyRoot); err != nil {
		return "", fmt.Errorf("delete legacy resource cache %s: %w", legacyRoot, err)
	}

	return "Deleted legacy resource cache at " + legacyRoot, nil
}

func discardOutdatedCache(ctx context.Context) (string, error) {
	cache, err := resource.NewDefaultCache()
	if err != nil {
		return "", err
	}
	discarded, err := cache.DiscardOutdated(ctx)
	if err != nil || !discarded {
		return "", err
	}

	return "Deleted resource cache of an earlier version at " + cache.Root(), nil
}

// migrationPending reports whether migrate would move source to
// destination.
func migrationPending(source, destination string) (bool, error) {
	if _, err := os.Lstat(source); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}

		return false, fmt.Errorf("inspect migration source %s: %w", source, err)
	}
	if collides, err := pathsExist(destination, source); err != nil {
		return false, err
	} else if collides {
		return false, fmt.Errorf("%w: %s", errDestinationExists, destination)
	}

	return true, nil
}

// migrate moves source to destination with a single rename, so an
// interruption leaves the data complete at exactly one of the two locations.
// It reports whether this call moved source.
func migrate(source, destination string) (bool, error) {
	if pending, err := migrationPending(source, destination); !pending || err != nil {
		return false, err
	}

	if err := os.MkdirAll(filepath.Dir(destination), migrationDirPerm); err != nil {
		return false, fmt.Errorf("create parent directory for %s: %w", destination, err)
	}
	if err := os.Rename(source, destination); err != nil {
		if _, statErr := os.Lstat(source); errors.Is(statErr, os.ErrNotExist) {
			// A concurrent invocation moved it first.
			return false, nil
		}
		if errors.Is(err, syscall.EXDEV) {
			return false, fmt.Errorf(
				"move %s to %s: the locations are on different filesystems; "+
					"move it manually: %w",
				source, destination, err,
			)
		}

		return false, fmt.Errorf("move %s to %s: %w", source, destination, err)
	}

	return true, nil
}
