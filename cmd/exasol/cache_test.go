// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/launcherpaths"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/spf13/cobra"
)

func TestCacheCommandsDoNotUseDeploymentDirectoryConcerns(t *testing.T) {
	t.Parallel()

	commands := map[string]*cobra.Command{
		"cache":        cacheCmd,
		"cache list":   cacheListCmd,
		"cache clean":  cacheCleanCmd,
		"cache unlock": cacheUnlockCmd,
		"diag cache":   diagCacheCmd,
	}
	for name, cmd := range commands {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if deploymentFileLoggingIsRequired(cmd) {
				t.Fatalf("expected %s to not require deployment file logging", name)
			}
			if deploymentCompatibilityIsRequired(cmd) {
				t.Fatalf("expected %s to not require deployment compatibility", name)
			}
			if deploymentDirMustBeInitialized(cmd) {
				t.Fatalf("expected %s to not require initialized deployment dir", name)
			}
		})
	}
}

//nolint:paralleltest // modifies process environment and global flag state.
func TestCacheListCommandShowsEmptyCache(t *testing.T) {
	// Given
	home := t.TempDir()
	cacheHome := t.TempDir()
	setCacheCommandTestEnv(t, home, cacheHome)
	oldOutputJSON := commonFlags.OutputJson
	commonFlags.OutputJson = false
	t.Cleanup(func() {
		commonFlags.OutputJson = oldOutputJSON
	})

	cmd := *cacheListCmd
	cmd.SetContext(withTestLocker(t.Context()))
	var buf bytes.Buffer
	var stderr bytes.Buffer
	cmd.SetOut(&buf)
	resetTerminalMessages()

	// When
	if err := cmd.RunE(&cmd, nil); err != nil {
		t.Fatalf("expected cache list to succeed, got %v", err)
	}
	writeTerminalMessages(terminalConfig{stdout: &buf, stderr: &stderr, showCallsToAction: true})

	// Then
	if stderr.String() != "" {
		t.Fatalf("expected no stderr output, got %q", stderr.String())
	}

	expectedCacheRoot, err := launcherpaths.CacheRootPath()
	if err != nil {
		t.Fatalf("failed to resolve expected cache root: %v", err)
	}
	if !strings.Contains(buf.String(), "Cache root: "+expectedCacheRoot) {
		t.Fatalf("expected cache root in output, got %q", buf.String())
	}
	if !strings.Contains(buf.String(), "No cached resources.") {
		t.Fatalf("expected empty-cache message, got %q", buf.String())
	}
}

// runCacheUnlock runs `exasol cache unlock`, requires that it writes nothing
// to standard output, and returns its standard error and error.
func runCacheUnlock(t *testing.T) (string, error) {
	t.Helper()

	cmd := *cacheUnlockCmd
	cmd.SetContext(withTestLocker(t.Context()))
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	resetTerminalMessages()
	err := cmd.RunE(&cmd, nil)
	writeTerminalMessages(terminalConfig{stdout: &stdout, stderr: &stderr, showCallsToAction: true})
	if stdout.Len() > 0 {
		t.Fatalf("expected no stdout, got %q", stdout.String())
	}

	return stderr.String(), err
}

func cacheRootForTest(t *testing.T) string {
	t.Helper()

	root, err := launcherpaths.CacheRootPath()
	if err != nil {
		t.Fatalf("resolve cache root: %v", err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("create cache root: %v", err)
	}

	return root
}

//nolint:paralleltest // mutates shared terminal message queues and global env
func TestCacheUnlockCommandRemovesAnOlderVersionLockAndSaysSoOnStderr(t *testing.T) {
	// Given a cache lock that an older launcher version left
	setCacheCommandTestEnv(t, t.TempDir(), t.TempDir())
	marker := filepath.Join(cacheRootForTest(t), ".dirmutex.exclusive")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	// When
	stderr, err := runCacheUnlock(t)
	// Then
	if err != nil {
		t.Fatalf("expected cache unlock to succeed, got %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("expected the marker to be removed, got %v", statErr)
	}
	if !strings.Contains(stderr, "Removed the resource cache lock") {
		t.Fatalf("expected the removal on stderr, got %q", stderr)
	}
}

//nolint:paralleltest // mutates shared terminal message queues and global env
func TestCacheUnlockCommandSaysThatThereWasNoLockToRemove(t *testing.T) {
	// Given a cache without a lock of an older launcher version
	setCacheCommandTestEnv(t, t.TempDir(), t.TempDir())

	// When
	stderr, err := runCacheUnlock(t)
	// Then
	if err != nil {
		t.Fatalf("expected cache unlock to succeed, got %v", err)
	}
	if !strings.Contains(stderr, "There was no resource cache lock") {
		t.Fatalf("expected the absence of a lock on stderr, got %q", stderr)
	}
}

//nolint:paralleltest // mutates shared terminal message queues and global env
func TestCacheUnlockCommandFailsWhileThisVersionUsesTheCache(t *testing.T) {
	// Given a launcher of this version uses the cache, which also carries an
	// older version's lock
	setCacheCommandTestEnv(t, t.TempDir(), t.TempDir())
	root := cacheRootForTest(t)
	other := locking.NewOSLocker()
	other.SetCommand("exasol deploy")
	handle, err := other.Lock(t.Context(), root, locking.Exclusive)
	if err != nil {
		t.Fatalf("lock the cache: %v", err)
	}
	t.Cleanup(func() { _ = handle.Release() })
	marker := filepath.Join(root, ".dirmutex.exclusive")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	// When
	_, err = runCacheUnlock(t)

	// Then
	if _, inUse := errors.AsType[*locking.InUseError](err); !inUse {
		t.Fatalf("expected an in-use error, got %v", err)
	}
	if !strings.Contains(err.Error(), "`exasol deploy`") {
		t.Fatalf("expected the holder in the error, got %v", err)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("expected the marker to stay, got %v", statErr)
	}
}

func TestCacheListCommandRegistersJSONFlag(t *testing.T) {
	t.Parallel()

	if cacheListCmd.Flags().Lookup("json") == nil {
		t.Fatal("expected cache list to register json output flag")
	}
}

func TestCacheCleanCommandRegistersCleanupFlags(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"invalid", "all", "incomplete", "dry-run"} {
		// When
		flag := cacheCleanCmd.Flags().Lookup(name)

		// Then
		if flag == nil {
			t.Fatalf("expected cache clean to register --%s", name)
		}
	}
	for _, name := range []string{"invalid", "all", "incomplete"} {
		// When
		flag := cacheCleanCmd.Flags().Lookup(name)
		annotations := flag.Annotations["cobra_annotation_mutually_exclusive"]
		// Then
		if len(annotations) != 1 || annotations[0] != "invalid all incomplete" {
			t.Fatalf(
				"expected --%s mutually exclusive with cleanup selectors, got %+v",
				name,
				annotations,
			)
		}
	}
}

//nolint:paralleltest // modifies global clean option state.
func TestCacheCleanRejectsMultipleCleanupSelectors(t *testing.T) {
	// Given
	oldOpts := cacheCleanOpts
	cacheCleanOpts.Invalid = true
	cacheCleanOpts.All = false
	cacheCleanOpts.Incomplete = true
	cacheCleanOpts.DryRun = true
	t.Cleanup(func() {
		cacheCleanOpts = oldOpts
	})

	// When
	cmd := &cobra.Command{Use: "clean"}
	err := cacheCleanCmd.RunE(cmd, nil)

	// Then
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected mutually exclusive flag error, got %v", err)
	}
}

func TestCacheUnlockHelpWarnsAboutOlderLauncherVersions(t *testing.T) {
	t.Parallel()

	if !strings.Contains(cacheUnlockCmd.Long,
		"cannot detect whether an older launcher version is still running") {
		t.Fatalf("expected cache unlock warning, got %q", cacheUnlockCmd.Long)
	}
}

func TestDiagCacheHelpDescribesReadOnlyBehavior(t *testing.T) {
	t.Parallel()

	if !strings.Contains(diagCacheCmd.Long, "without removing artifacts") ||
		!strings.Contains(diagCacheCmd.Long, "rewriting metadata") ||
		!strings.Contains(diagCacheCmd.Long, "clearing cache locks") {
		t.Fatalf("expected read-only diagnostic help, got %q", diagCacheCmd.Long)
	}
}

func TestRenderCacheListTextIncludesLastUsedTimestamp(t *testing.T) {
	t.Parallel()

	// Given
	var buf bytes.Buffer

	// When
	if err := renderCacheListText(&buf, "/cache", []resource.CacheEntryInfo{
		cacheEntryInfoFixture(),
	}); err != nil {
		t.Fatalf("expected text render to succeed, got %v", err)
	}

	// Then
	output := buf.String()
	for _, expected := range []string{
		"Cache root: /cache",
		"tofu last_used=",
		"last_used=2026-06-08T12:00:00Z",
		"size=1.5 KB",
		"path=artifacts/identity",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected %q in output, got %q", expected, output)
		}
	}
}

func TestRenderCacheCleanTextUsesDryRunAndInvalidWording(t *testing.T) {
	t.Parallel()

	// Given
	var buf bytes.Buffer

	// When
	err := renderCacheCleanText(&buf, resource.CleanSummary{
		Mode:           "invalid",
		DryRun:         true,
		RemovedEntries: 2,
		RemovedBytes:   2 * 1024 * 1024,
		InvalidEntries: 2,
	})
	if err != nil {
		t.Fatalf("expected clean summary render to succeed, got %v", err)
	}

	// Then
	output := buf.String()
	for _, expected := range []string{
		"Would remove 2 resource(s), 2 MB (mode: invalid).",
		"Invalid artifacts: 2",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected %q in output, got %q", expected, output)
		}
	}
}

func TestRenderCacheDiagnosticsTextIncludesCacheState(t *testing.T) {
	t.Parallel()

	// Given
	var buf bytes.Buffer
	report := resource.DiagnosticReport{
		CacheRoot:     "/cache",
		ConfigPath:    "/config/resources.yaml",
		ConfigExists:  true,
		RetentionDays: 30,
		IndexPath:     "/cache/index.json",
		IndexExists:   true,
		Lock: resource.CacheLockStatus{
			Locked:  true,
			Holders: []locking.Holder{{Command: "exasol deploy", PID: 4711}},
		},
		ArtifactCount:    1,
		TotalBytes:       3 * 1024 * 1024 * 1024,
		StaleCandidates:  1,
		InvalidArtifacts: 1,
		MissingFiles:     []string{"/cache/missing"},
		UnexpectedPaths:  []string{"/cache/unexpected"},
		Entries: []resource.DiagnosticEntry{
			{
				CacheEntryInfo:  cacheEntryInfoFixture(),
				Stale:           true,
				IntegrityStatus: "mismatch",
			},
		},
	}

	// When
	if err := renderCacheDiagnosticsText(&buf, report); err != nil {
		t.Fatalf("expected diagnostics render to succeed, got %v", err)
	}

	// Then
	output := buf.String()
	for _, expected := range []string{
		"Cache root: /cache",
		"Config file: /config/resources.yaml",
		"Index file: index.json",
		"Config status: ok (retention_days=30)",
		"Index status: ok",
		"Lock status: in use by `exasol deploy` (process 4711)",
		"Total size: 3 GB",
		"Invalid artifacts: 1",
		"tofu integrity=mismatch stale=true path=artifacts/identity",
		"Missing: missing",
		"Unexpected: unexpected",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected %q in output, got %q", expected, output)
		}
	}
}

func TestCacheLockStatusLineNamesTheOlderVersionLock(t *testing.T) {
	t.Parallel()

	// Given
	lock := resource.CacheLockStatus{Locked: true, MarkerPath: "/cache/.dirmutex.exclusive"}

	// When
	line := cacheLockStatusLine(lock)

	// Then
	want := "Lock status: locked by an older launcher version through /cache/.dirmutex.exclusive"
	if line != want {
		t.Fatalf("expected %q, got %q", want, line)
	}
}

func TestFormatCachePathReturnsRelativePathsInsideCacheRoot(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		cacheRoot string
		pathValue string
		expected  string
	}{
		{
			name:      "inside root",
			cacheRoot: "/cache",
			pathValue: "/cache/artifacts/tofu/download.tgz",
			expected:  "artifacts/tofu/download.tgz",
		},
		{
			name:      "outside root",
			cacheRoot: "/cache",
			pathValue: "/config/resources.yaml",
			expected:  "/config/resources.yaml",
		},
		{
			name:      "already relative",
			cacheRoot: "/cache",
			pathValue: "artifacts/tofu",
			expected:  "artifacts/tofu",
		},
	}
	for _, test := range tests {
		if actual := formatCachePath(test.cacheRoot, test.pathValue); actual != test.expected {
			t.Fatalf("%s: expected %q, got %q", test.name, test.expected, actual)
		}
	}
}

func TestFormatByteSizeUsesHumanFriendlyUnits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		size     int64
		expected string
	}{
		{size: 42, expected: "42 B"},
		{size: 1024, expected: "1 KB"},
		{size: 1536, expected: "1.5 KB"},
		{size: 2 * 1024 * 1024, expected: "2 MB"},
		{size: 5*1024*1024 + 512*1024, expected: "5.5 MB"},
		{size: 3 * 1024 * 1024 * 1024, expected: "3 GB"},
	}
	for _, test := range tests {
		if actual := formatByteSize(test.size); actual != test.expected {
			t.Fatalf("expected %d bytes to render as %q, got %q", test.size, test.expected, actual)
		}
	}
}

func cacheEntryInfoFixture() resource.CacheEntryInfo {
	return resource.CacheEntryInfo{
		ID:          "identity",
		ResourceIDs: []string{"tofu"},
		URL:         "https://example.com/tofu",
		Identity:    "sha256:" + strings.Repeat("a", 64),
		Path:        "artifacts/identity",
		CreatedAt:   time.Date(2026, 6, 8, 11, 0, 0, 0, time.UTC),
		LastUsedAt:  time.Date(2026, 6, 8, 12, 0, 0, 0, time.UTC),
		SizeBytes:   1536,
	}
}

func setCacheCommandTestEnv(t *testing.T, home, cacheHome string) {
	t.Helper()

	setTestHome(t, home)
	switch runtime.GOOS {
	case "windows":
		t.Setenv("LOCALAPPDATA", cacheHome)
	case "darwin":
		t.Setenv("HOME", home)
	default:
		t.Setenv("XDG_CACHE_HOME", cacheHome)
	}
}
