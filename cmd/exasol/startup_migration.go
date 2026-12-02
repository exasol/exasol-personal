// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/directorymutex"
	"github.com/exasol/exasol-personal/internal/launcherpaths"
	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/util"
	"github.com/spf13/cobra"
)

const (
	migrationDirPerm = 0o700
	// Both legacy roots sit two levels below a launcher-owned .exasol
	// directory: .exasol/personal/deployments and .exasol/personal/runtime-artifacts.
	legacyDirDepth = 3
)

var (
	errDestinationExists       = errors.New("migration destination already exists")
	errDeploymentNameCollision = errors.New("a deployment with the same name exists")
	errMigrationInterrupted    = errors.New("migration interrupted")
)

var legacyDeploymentRunningFn = deploy.LocalDeploymentRunning

// runStartupMigration runs on every start, so an item it warns about and
// keeps at its legacy location moves on a later start.
func runStartupMigration(ctx context.Context, out io.Writer) []pathMigrationDeferralError {
	changed := false
	for _, step := range []func() (string, error){
		moveLegacyFileStep(
			"cache configuration",
			launcherpaths.LegacyResourceConfigFilePath,
			launcherpaths.ResourceConfigFilePath,
		),
		deleteLegacyCache,
		func() (string, error) { return discardOutdatedCache(ctx) },
		moveLegacyFileStep(
			"SQL history",
			launcherpaths.LegacyHistoryFilePath,
			launcherpaths.HistoryFilePath,
		),
	} {
		message, err := step()
		if message != "" {
			changed = true
			_, _ = fmt.Fprintln(out, message)
		}
		if err != nil {
			warnMigration(out, err)
		}
	}
	deferred, movedDeployment := migrateLegacyDeployments(ctx, out)
	// Removal attempts disturb concurrent launchers on Windows, so only a start
	// that moved something out of the legacy directories cleans them up.
	if changed || movedDeployment {
		removeEmptyLegacyDirs()
	}

	return deferred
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
	ctx context.Context, out io.Writer,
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
		moved, err := migrateLegacyDeployment(ctx, legacyPath, filepath.Join(newRoot, name))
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
// launcher starts using the deployment in between and then loses it. The
// lock marker moves with the directory and is released at the new location.
func migrateLegacyDeployment(ctx context.Context, legacyPath, newPath string) (bool, error) {
	if collides, err := pathsExist(newPath, legacyPath); err != nil {
		return false, err
	} else if collides {
		return false, fmt.Errorf(
			"%w at %s; rename or remove one of them",
			errDeploymentNameCollision, newPath,
		)
	}

	mutex, err := directorymutex.New(legacyPath)
	if errors.Is(err, os.ErrNotExist) {
		// A concurrent invocation moved it after the listing.
		return false, nil
	} else if err != nil {
		return false, err
	}
	acquired, err := mutex.AcquireExclusiveIfUnlocked()
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if !acquired {
		return false, &pathMigrationDeferralError{
			legacyPath: legacyPath,
			newPath:    newPath,
			reason:     migrationLocked,
		}
	}

	return migrateLockedLegacyDeployment(ctx, mutex, legacyPath, newPath)
}

func migrateLockedLegacyDeployment(
	ctx context.Context, mutex *directorymutex.DirectoryMutex, legacyPath, newPath string,
) (bool, error) {
	releaseCtx := context.WithoutCancel(ctx)
	// The running check can query the container engine for a while, so an
	// interruption must not leave the lock behind.
	keepLock, _ := util.RegisterOnceSignalHandler(func() {
		_ = mutex.ReleaseExclusive(releaseCtx)
	})
	running, err := legacyDeploymentRunningFn(ctx, config.NewDeploymentDir(legacyPath))
	if !keepLock() {
		return false, errMigrationInterrupted
	}
	// Creating the lock marker can race a concurrent migration's move, which
	// then carries the marker to newPath.
	if _, statErr := os.Lstat(legacyPath); errors.Is(statErr, os.ErrNotExist) {
		return false, releaseMigrationLock(releaseCtx, newPath)
	}

	if err != nil || running {
		if releaseErr := releaseMigrationLock(releaseCtx, legacyPath); releaseErr != nil {
			return false, releaseErr
		}
		deferral := &pathMigrationDeferralError{
			legacyPath: legacyPath, newPath: newPath, reason: migrationRunning,
		}
		if err != nil {
			deferral.reason, deferral.cause = migrationStateUnknown, err
		}

		return false, deferral
	}

	moved, err := migrate(legacyPath, newPath)
	lockedPath := legacyPath
	if moved {
		lockedPath = newPath
		removePathMigrationReminders(newPath)
	}
	if releaseErr := releaseMigrationLock(releaseCtx, lockedPath); releaseErr != nil {
		return moved, errors.Join(err, releaseErr)
	}

	return moved, err
}

func releaseMigrationLock(ctx context.Context, path string) error {
	mutex, err := directorymutex.New(path)
	if err == nil {
		err = mutex.ReleaseExclusive(ctx)
	}
	if err != nil {
		return fmt.Errorf(
			"release the migration lock on %s: %w; if no launcher is running, "+
				"clear it with `exasol diag unlock%s`",
			path, err, config.NewDeploymentDir(path).CLISelection(),
		)
	}

	return nil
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

		moved, err := migrate(legacy, destination)
		if errors.Is(err, errDestinationExists) || (err == nil && !moved) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("migrate %s: %w", what, err)
		}

		return fmt.Sprintf("Migrated %s to %s", what, destination), nil
	}
}

func deleteLegacyCache() (string, error) {
	legacyRoot, err := launcherpaths.LegacyCacheRootPath()
	if err != nil {
		return "", err
	}

	exists, err := pathExists(legacyRoot)
	if err != nil || !exists {
		return "", err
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

// migrate moves source to destination with a single rename, so an
// interruption leaves the data complete at exactly one of the two locations.
// It reports whether this call moved source.
func migrate(source, destination string) (bool, error) {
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
