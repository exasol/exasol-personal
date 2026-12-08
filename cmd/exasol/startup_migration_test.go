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
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/launcherpaths"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func seedLegacyDeployment(t *testing.T, name string) string {
	t.Helper()

	legacyRoot, err := launcherpaths.LegacyDeploymentsRootPath()
	require.NoError(t, err)
	path := filepath.Join(legacyRoot, name)
	seedFile(t, filepath.Join(path, "deployment.json"), "{}")

	return path
}

func seedFile(t *testing.T, path, content string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func newDeploymentPath(t *testing.T, name string) string {
	t.Helper()

	path, err := launcherpaths.NamedDeploymentDirPath(name)
	require.NoError(t, err)

	return path
}

func requireFileContent(t *testing.T, path, want string) {
	t.Helper()

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, want, string(got))
}

func runStartupMigrationForTest(t *testing.T) string {
	t.Helper()

	var out strings.Builder
	resetTerminalMessages()
	ctx := runStartupPathMigration(withTestLocker(context.Background()), &out)
	queueDeferredPathMigrationCTAs(ctx, false)
	writeTerminalCallsToAction(&out, true)

	return out.String()
}

// requireNotInUse fails unless no launcher holds dir, also through a lock of
// an older launcher version.
func requireNotInUse(t *testing.T, dir string) {
	t.Helper()

	state, err := locking.NewOSLocker().Inspect(dir)
	require.NoError(t, err)
	require.Equal(t, locking.State{}, state)
}

// holdFromOtherLauncher locks dir as another launcher command would.
func holdFromOtherLauncher(t *testing.T, dir string, mode locking.Mode) {
	t.Helper()

	other := locking.NewOSLocker()
	other.SetCommand("exasol shell")
	handle, err := other.Lock(t.Context(), dir, mode)
	require.NoError(t, err)
	t.Cleanup(func() { _ = handle.Release() })
}

// syncBuilder collects output written while another goroutine reads it.
type syncBuilder struct {
	mu      sync.Mutex
	builder strings.Builder
}

func (b *syncBuilder) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.builder.Write(p)
}

func (b *syncBuilder) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.builder.String()
}

func fakeLegacyDeploymentRunning(t *testing.T, running bool, err error) {
	t.Helper()

	original := legacyDeploymentRunningFn
	legacyDeploymentRunningFn = func(context.Context, config.DeploymentDir) (bool, error) {
		return running, err
	}
	t.Cleanup(func() { legacyDeploymentRunningFn = original })
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_AppliesChangesAutomaticallyWithoutPrompting(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	seedLegacyDeployment(t, "default")

	// When nothing supplies interactive input
	runStartupMigrationForTest(t)

	// Then
	require.FileExists(t, filepath.Join(newDeploymentPath(t, "default"), "deployment.json"))
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_ReportsWhatItChanged(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	seedLegacyDeployment(t, "default")

	// When
	out := runStartupMigrationForTest(t)

	// Then
	newRoot := filepath.Dir(newDeploymentPath(t, "default"))
	require.Contains(t, out, "Migrated managed deployments to "+newRoot)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_StaysQuietWhenNothingToMigrate(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())

	// When
	out := runStartupMigrationForTest(t)

	// Then
	require.Empty(t, out)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_MovesKeptDeploymentOnALaterStart(t *testing.T) {
	// Given a deployment kept at the legacy location while it ran
	setTestHome(t, t.TempDir())
	legacyPath := seedLegacyDeployment(t, "default")
	fakeLegacyDeploymentRunning(t, true, nil)
	runStartupMigrationForTest(t)
	require.DirExists(t, legacyPath)
	fakeLegacyDeploymentRunning(t, false, nil)

	// When
	runStartupMigrationForTest(t)

	// Then
	require.DirExists(t, newDeploymentPath(t, "default"))
	require.NoDirExists(t, legacyPath)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_ResumesInterruptedMigration(t *testing.T) {
	// Given an earlier run moved "default" but stopped before "staging"
	setTestHome(t, t.TempDir())
	legacyPath := seedLegacyDeployment(t, "staging")
	require.NoError(t, os.MkdirAll(newDeploymentPath(t, "default"), 0o700))

	// When
	runStartupMigrationForTest(t)

	// Then
	require.DirExists(t, newDeploymentPath(t, "default"))
	require.DirExists(t, newDeploymentPath(t, "staging"))
	require.NoDirExists(t, legacyPath)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_MovesLegacyCacheConfig(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	legacyPath, err := launcherpaths.LegacyResourceConfigFilePath()
	require.NoError(t, err)
	seedFile(t, legacyPath, "retention_days: 45\n")

	// When
	runStartupMigrationForTest(t)

	// Then
	newPath, err := launcherpaths.ResourceConfigFilePath()
	require.NoError(t, err)
	requireFileContent(t, newPath, "retention_days: 45\n")
	require.NoFileExists(t, legacyPath)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_KeepsSettingsFilesAlreadyAtTheNewLocation(t *testing.T) {
	// Given cache configuration and SQL history at both their legacy and new locations
	setTestHome(t, t.TempDir())
	pairs := []struct{ legacy, current func() (string, error) }{
		{launcherpaths.LegacyResourceConfigFilePath, launcherpaths.ResourceConfigFilePath},
		{launcherpaths.LegacyHistoryFilePath, launcherpaths.HistoryFilePath},
	}
	for _, pair := range pairs {
		legacyPath, err := pair.legacy()
		require.NoError(t, err)
		seedFile(t, legacyPath, "legacy")
		newPath, err := pair.current()
		require.NoError(t, err)
		seedFile(t, newPath, "new")
	}

	// When
	runStartupMigrationForTest(t)

	// Then the new files keep their content
	for _, pair := range pairs {
		newPath, err := pair.current()
		require.NoError(t, err)
		requireFileContent(t, newPath, "new")
	}
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_DeletesLegacyCache(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	legacyRoot, err := launcherpaths.LegacyCacheRootPath()
	require.NoError(t, err)
	seedFile(t, filepath.Join(legacyRoot, "artifacts", "nano.tar"), "image")

	// When
	out := runStartupMigrationForTest(t)

	// Then
	require.NoDirExists(t, legacyRoot)
	require.Contains(t, out, "Deleted legacy resource cache at "+legacyRoot)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_DeletesACacheOfAnEarlierVersion(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	cacheRoot, err := launcherpaths.CacheRootPath()
	require.NoError(t, err)
	seedFile(t, filepath.Join(cacheRoot, "index.json"), `{"version": 1}`)
	seedFile(t, filepath.Join(cacheRoot, "artifacts", "nano.tar"), "image")

	// When
	out := runStartupMigrationForTest(t)

	// Then
	require.NoDirExists(t, filepath.Join(cacheRoot, "artifacts"))
	require.Contains(t, out, "Deleted resource cache of an earlier version at "+cacheRoot)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_RemovesEmptiedLegacyDirectories(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	legacyDeployment := seedLegacyDeployment(t, "default")
	legacyCache, err := launcherpaths.LegacyCacheRootPath()
	require.NoError(t, err)
	seedFile(t, filepath.Join(legacyCache, "artifacts", "nano.tar"), "image")

	// When
	runStartupMigrationForTest(t)

	// Then
	require.NoDirExists(t, filepath.Dir(filepath.Dir(legacyDeployment)))
	require.NoDirExists(t, filepath.Dir(filepath.Dir(legacyCache)))
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_LeavesLegacyDirectoriesAloneWhenNothingMoves(t *testing.T) {
	// Given an empty legacy deployments root left behind by an earlier start
	setTestHome(t, t.TempDir())
	legacyRoot, err := launcherpaths.LegacyDeploymentsRootPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(legacyRoot, 0o700))

	// When a start finds nothing to migrate
	runStartupMigrationForTest(t)

	// Then it does not attempt to remove legacy directories
	require.DirExists(t, legacyRoot)
}

//nolint:paralleltest // home-directory environment and working directory are process-global.
func TestRunStartupMigration_KeepsLegacyDirectoryThatIsTheWorkingDirectory(t *testing.T) {
	// Given the working directory is the legacy deployments root
	setTestHome(t, t.TempDir())
	legacyRoot := filepath.Dir(seedLegacyDeployment(t, "default"))
	t.Chdir(legacyRoot)

	// When
	runStartupMigrationForTest(t)

	// Then
	require.DirExists(t, legacyRoot)
	_, err := os.Getwd()
	require.NoError(t, err)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_KeepsLegacyDirectoryThatStillHoldsContent(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	legacyRoot, err := launcherpaths.LegacyDeploymentsRootPath()
	require.NoError(t, err)
	notes := filepath.Join(legacyRoot, "notes.txt")
	seedFile(t, notes, "keep")

	// When
	runStartupMigrationForTest(t)

	// Then
	require.FileExists(t, notes)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_KeepsRunningLegacyDeploymentAndMigratesTheRest(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	fakeLegacyDeploymentRunning(t, true, nil)
	legacyPath := seedLegacyDeployment(t, "default")
	legacyCache, err := launcherpaths.LegacyCacheRootPath()
	require.NoError(t, err)
	seedFile(t, filepath.Join(legacyCache, "artifacts", "nano.tar"), "image")

	// When
	out := runStartupMigrationForTest(t)

	// Then
	require.Contains(t, out, "Migration pending for "+legacyPath)
	require.Contains(t, out, "exasol stop --deployment-dir "+legacyPath)
	require.DirExists(t, legacyPath)
	require.NoDirExists(t, legacyCache)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_KeepsLegacyDeploymentWhoseStateIsUnknown(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	fakeLegacyDeploymentRunning(t, false, errors.New("engine unavailable"))
	legacyPath := seedLegacyDeployment(t, "default")

	// When
	out := runStartupMigrationForTest(t)

	// Then
	require.Contains(t, out, "Migration pending for "+legacyPath)
	require.Contains(t, out, "engine unavailable")
	require.DirExists(t, legacyPath)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_KeepsLegacyDeploymentInUse(t *testing.T) {
	// Given another launcher command uses a legacy deployment
	setTestHome(t, t.TempDir())
	legacyPath := seedLegacyDeployment(t, "default")
	holdFromOtherLauncher(t, legacyPath, locking.Shared)

	// When
	out := runStartupMigrationForTest(t)

	// Then the deployment stays, and the other launcher still holds it
	require.Contains(t, out, "Migration pending for "+legacyPath)
	require.Contains(t, out, "Close every exasol shell or other launcher command using it")
	require.NotContains(t, out, "exasol diag unlock")
	require.DirExists(t, legacyPath)
	state, err := locking.NewOSLocker().Inspect(legacyPath)
	require.NoError(t, err)
	require.True(t, state.InUse)
	require.Equal(t, "exasol shell", state.Holders[0].Command)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_KeepsLegacyDeploymentLockedByAnOlderVersion(t *testing.T) {
	// Given
	setTestHome(t, t.TempDir())
	legacyPath := seedLegacyDeployment(t, "default")
	seedFile(t, filepath.Join(legacyPath, ".dirmutex.exclusive"), "")

	// When
	out := runStartupMigrationForTest(t)

	// Then
	require.Contains(t, out, "Migration pending for "+legacyPath)
	require.Contains(t, out, "If no older launcher version is running")
	require.Contains(t, out, "exasol diag unlock --deployment-dir "+legacyPath)
	require.DirExists(t, legacyPath)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_MovesLegacyDeploymentUnderItsExclusiveLock(t *testing.T) {
	// Given a legacy deployment whose running check observes its lock
	setTestHome(t, t.TempDir())
	seedLegacyDeployment(t, "default")
	var observed locking.State
	original := legacyDeploymentRunningFn
	legacyDeploymentRunningFn = func(
		_ context.Context, deployment config.DeploymentDir,
	) (bool, error) {
		var err error
		observed, err = locking.NewOSLocker().Inspect(deployment.Root())
		require.NoError(t, err)

		return false, nil
	}
	t.Cleanup(func() { legacyDeploymentRunningFn = original })

	// When
	runStartupMigrationForTest(t)

	// Then the deployment was locked while checked and moved unlocked
	require.True(t, observed.InUse)
	newPath := newDeploymentPath(t, "default")
	require.DirExists(t, newPath)
	requireNotInUse(t, newPath)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_LeavesADeploymentMovedByAnotherLauncherUnlocked(t *testing.T) {
	// Given another launcher moves the legacy deployment after its lock was
	// taken
	setTestHome(t, t.TempDir())
	legacyPath := seedLegacyDeployment(t, "default")
	newPath := newDeploymentPath(t, "default")
	original := legacyDeploymentRunningFn
	legacyDeploymentRunningFn = func(context.Context, config.DeploymentDir) (bool, error) {
		require.NoError(t, os.MkdirAll(filepath.Dir(newPath), 0o700))
		require.NoError(t, os.Rename(legacyPath, newPath))

		return false, nil
	}
	t.Cleanup(func() { legacyDeploymentRunningFn = original })

	// When
	out := runStartupMigrationForTest(t)

	// Then the moved deployment is left unlocked without a warning
	require.NotContains(t, out, "Warning")
	requireNotInUse(t, newPath)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_ReleasesTheLockOfAKeptRunningDeployment(t *testing.T) {
	// Given a running legacy deployment
	setTestHome(t, t.TempDir())
	fakeLegacyDeploymentRunning(t, true, nil)
	legacyPath := seedLegacyDeployment(t, "default")

	// When
	runStartupMigrationForTest(t)

	// Then it stays at its legacy location without a lock
	require.DirExists(t, legacyPath)
	requireNotInUse(t, legacyPath)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_WaitsForAnotherLauncherToFinishMigrating(t *testing.T) {
	// Given another launcher migrates
	setTestHome(t, t.TempDir())
	legacyPath := seedLegacyDeployment(t, "default")
	durableRoot, err := launcherpaths.DurableRootPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(durableRoot, 0o700))
	other, err := locking.NewOSLocker().Lock(t.Context(), durableRoot, locking.Exclusive)
	require.NoError(t, err)

	// When this launcher starts
	var out syncBuilder
	done := make(chan []pathMigrationDeferralError)
	go func() {
		done <- runStartupMigration(withTestLocker(context.Background()), &out)
	}()

	// Then it says that it waits, and migrates after the other launcher
	require.Eventually(t, func() bool {
		return strings.Contains(out.String(), "Waiting for another launcher to finish migrating")
	}, 5*time.Second, 10*time.Millisecond)
	require.DirExists(t, legacyPath)
	require.NoError(t, other.Release())
	require.Empty(t, <-done)
	require.DirExists(t, newDeploymentPath(t, "default"))
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_ChecksKeptItemsAlongsideOtherLaunchers(t *testing.T) {
	// Given a running legacy deployment, a legacy settings file that the one at
	// its new location replaces, and another launcher checking them
	setTestHome(t, t.TempDir())
	fakeLegacyDeploymentRunning(t, true, nil)
	legacyPath := seedLegacyDeployment(t, "default")
	legacyHistory, err := launcherpaths.LegacyHistoryFilePath()
	require.NoError(t, err)
	seedFile(t, legacyHistory, "legacy")
	history, err := launcherpaths.HistoryFilePath()
	require.NoError(t, err)
	seedFile(t, history, "new")
	durableRoot, err := launcherpaths.DurableRootPath()
	require.NoError(t, err)
	holdFromOtherLauncher(t, durableRoot, locking.Shared)
	ctx, cancel := context.WithTimeout(withTestLocker(t.Context()), 2*time.Second)
	defer cancel()

	// When this launcher starts
	var out strings.Builder
	deferred := runStartupMigration(ctx, &out)

	// Then it keeps the deployment without waiting for the other launcher
	require.Len(t, deferred, 1)
	require.Equal(t, legacyPath, deferred[0].legacyPath)
	require.NotContains(t, out.String(), "Waiting for another launcher")
	require.NotContains(t, out.String(), "skipped the migration")
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_KeepsLegacyDeploymentInUseWithoutWaiting(t *testing.T) {
	// Given another launcher command changes a legacy deployment
	setTestHome(t, t.TempDir())
	legacyPath := seedLegacyDeployment(t, "default")
	holdFromOtherLauncher(t, legacyPath, locking.Exclusive)
	ctx, cancel := context.WithTimeout(withTestLocker(t.Context()), time.Minute)
	defer cancel()

	// When this launcher starts
	done := make(chan []pathMigrationDeferralError, 1)
	go func() { done <- runStartupMigration(ctx, io.Discard) }()

	// Then it keeps the deployment at once
	select {
	case deferred := <-done:
		require.Len(t, deferred, 1)
		require.Equal(t, migrationInUse, deferred[0].reason)
	case <-time.After(5 * time.Second):
		t.Fatal("the migration waited for the deployment")
	}
	require.DirExists(t, legacyPath)
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_ChecksDeploymentsOnceWhenOtherItemsMove(t *testing.T) {
	// Given a legacy history file and a stopped legacy deployment
	setTestHome(t, t.TempDir())
	checks := 0
	original := legacyDeploymentRunningFn
	legacyDeploymentRunningFn = func(context.Context, config.DeploymentDir) (bool, error) {
		checks++

		return false, nil
	}
	t.Cleanup(func() { legacyDeploymentRunningFn = original })
	seedLegacyDeployment(t, "default")
	legacyHistory, err := launcherpaths.LegacyHistoryFilePath()
	require.NoError(t, err)
	seedFile(t, legacyHistory, "legacy")

	// When
	runStartupMigrationForTest(t)

	// Then both move, and the deployment's state was checked once
	require.DirExists(t, newDeploymentPath(t, "default"))
	require.Equal(t, 1, checks)
}

func TestRawArgsRequestShellCompletion_SkipsShellCompletion(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{cobra.ShellCompRequestCmd, "status", ""},
		{cobra.ShellCompNoDescRequestCmd, "status", ""},
		{"completion", "bash"},
	} {
		// When
		skipped := rawArgsRequestShellCompletion(args)

		// Then
		require.True(t, skipped, args)
	}
	require.False(t, rawArgsRequestShellCompletion([]string{"status"}))
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_KeepsCollidingLegacyDeploymentAndMigratesTheRest(t *testing.T) {
	// Given "default" at both roots and "staging" only at the legacy root
	setTestHome(t, t.TempDir())
	legacyDefault := seedLegacyDeployment(t, "default")
	legacyStaging := seedLegacyDeployment(t, "staging")
	newDefault := newDeploymentPath(t, "default")
	seedFile(t, filepath.Join(newDefault, "deployment.json"), "new")

	// When
	out := runStartupMigrationForTest(t)

	// Then
	require.Contains(t, out, "Warning: kept "+legacyDefault)
	require.Contains(t, out, newDefault)
	requireFileContent(t, filepath.Join(legacyDefault, "deployment.json"), "{}")
	requireFileContent(t, filepath.Join(newDefault, "deployment.json"), "new")
	require.NoDirExists(t, legacyStaging)
	require.DirExists(t, newDeploymentPath(t, "staging"))
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_WarnsAboutAFailedStepAndContinues(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("relies on POSIX directory permissions enforced for a non-root user")
	}

	// Given a legacy history file whose directory refuses the rename
	setTestHome(t, t.TempDir())
	legacyHistory, err := launcherpaths.LegacyHistoryFilePath()
	require.NoError(t, err)
	seedFile(t, legacyHistory, "SELECT 1;\n")
	//nolint:gosec // remove write bit to force the rename to fail
	require.NoError(t, os.Chmod(filepath.Dir(legacyHistory), 0o500))
	//nolint:gosec
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(legacyHistory), 0o700) })
	seedLegacyDeployment(t, "default")

	// When
	out := runStartupMigrationForTest(t)

	// Then
	require.Contains(t, out, "Warning: migrate SQL history")
	requireFileContent(t, legacyHistory, "SELECT 1;\n")
	require.DirExists(t, newDeploymentPath(t, "default"))
}

//nolint:paralleltest // home-directory environment is process-global.
func TestRunStartupMigration_ConcurrentInvocationsBothSucceed(t *testing.T) {
	for range 20 {
		// Given
		setTestHome(t, t.TempDir())
		for i := range 30 {
			seedLegacyDeployment(t, fmt.Sprintf("d%d", i))
		}

		// When
		type result struct {
			out      string
			deferred []pathMigrationDeferralError
		}
		results := make(chan result, 2)
		for range 2 {
			go func() {
				var out strings.Builder
				ctx := withTestLocker(context.Background())
				deferred := runStartupMigration(ctx, &out)
				results <- result{out: out.String(), deferred: deferred}
			}()
		}

		// Then
		for range 2 {
			finished := <-results
			require.NotContains(t, finished.out, "Warning")
			require.Empty(t, finished.deferred)
		}
		for i := range 30 {
			path := newDeploymentPath(t, fmt.Sprintf("d%d", i))
			require.DirExists(t, path)
			requireNotInUse(t, path)
		}
	}
}

func TestMigrate_FileMoves(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()
	source := filepath.Join(dir, "source", "history")
	destination := filepath.Join(dir, "destination", "history")
	seedFile(t, source, "some history")

	// When
	moved, err := migrate(source, destination)

	// Then
	require.NoError(t, err)
	require.True(t, moved)
	requireFileContent(t, destination, "some history")
	require.NoFileExists(t, source)
}

func TestMigrate_DirectoryMoves(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()
	source := filepath.Join(dir, "source", "deployment")
	destination := filepath.Join(dir, "destination", "deployment")
	seedFile(t, filepath.Join(source, "deployment.json"), "{}")

	// When
	moved, err := migrate(source, destination)

	// Then
	require.NoError(t, err)
	require.True(t, moved)
	requireFileContent(t, filepath.Join(destination, "deployment.json"), "{}")
	require.NoDirExists(t, source)
}

func TestMigrate_MissingSourceIsNoOp(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()
	destination := filepath.Join(dir, "destination")

	// When
	moved, err := migrate(filepath.Join(dir, "source"), destination)

	// Then
	require.NoError(t, err)
	require.False(t, moved)
	require.NoFileExists(t, destination)
}

func TestMigrate_DestinationAlreadyExistsIsRefused(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	destination := filepath.Join(dir, "destination")
	seedFile(t, source, "content")
	seedFile(t, destination, "existing content")

	// When
	_, err := migrate(source, destination)

	// Then
	require.ErrorIs(t, err, errDestinationExists)
	requireFileContent(t, source, "content")
	requireFileContent(t, destination, "existing content")
}

func TestMigrate_RenameFailureNamesBothPathsAndKeepsSource(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("relies on POSIX directory permissions enforced for a non-root user")
	}

	// Given a source whose parent directory refuses the rename
	dir := t.TempDir()
	sourceParent := filepath.Join(dir, "legacy")
	source := filepath.Join(sourceParent, "history")
	destination := filepath.Join(dir, "new", "history")
	seedFile(t, source, "some history")
	//nolint:gosec // remove write bit to force the rename to fail
	require.NoError(t, os.Chmod(sourceParent, 0o500))
	//nolint:gosec
	t.Cleanup(func() { _ = os.Chmod(sourceParent, 0o700) })

	// When
	_, err := migrate(source, destination)

	// Then
	require.ErrorContains(t, err, source)
	require.ErrorContains(t, err, destination)
	requireFileContent(t, source, "some history")
	require.NoFileExists(t, destination)
}

func TestMigrate_CrossFilesystemMoveAsksUserToMoveManually(t *testing.T) {
	t.Parallel()

	// Given
	if runtime.GOOS != "linux" {
		t.Skip("relies on /dev/shm being a separate mount")
	}
	//nolint:usetesting // t.TempDir is on the same filesystem as the source
	otherFilesystem, err := os.MkdirTemp("/dev/shm", "migrate")
	if err != nil {
		t.Skip("no writable /dev/shm")
	}
	t.Cleanup(func() { _ = os.RemoveAll(otherFilesystem) })
	source := filepath.Join(t.TempDir(), "history")
	destination := filepath.Join(otherFilesystem, "history")
	seedFile(t, source, "some history")

	// When
	_, err = migrate(source, destination)

	// Then
	if err == nil {
		t.Skip("temporary directory shares a filesystem with /dev/shm")
	}
	require.ErrorContains(t, err, "move it manually")
	require.ErrorContains(t, err, source)
	require.ErrorContains(t, err, destination)
	requireFileContent(t, source, "some history")
}
