// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/locking"
)

type testClock struct {
	now time.Time
}

func (c *testClock) Now() time.Time {
	return c.now
}

func TestEnsureCacheConfigCreatesDefaultAndRejectsInvalidRetention(t *testing.T) {
	t.Parallel()

	configPath := filepath.Join(t.TempDir(), "config", cacheConfigFileName)

	cfg, err := EnsureCacheConfig(configPath)
	if err != nil {
		t.Fatalf("expected default config creation, got error: %v", err)
	}
	if cfg.RetentionDays != defaultRetentionDays {
		t.Fatalf("expected default retention %d, got %d", defaultRetentionDays, cfg.RetentionDays)
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("expected config file to exist: %v", err)
	}
	if !strings.Contains(string(content), "retention_days: 30") {
		t.Fatalf("expected retention_days in config, got: %s", string(content))
	}

	if err := os.WriteFile(configPath, []byte("retention_days: 0\n"), filePerm); err != nil {
		t.Fatalf("failed to write invalid config: %v", err)
	}
	_, _, err = LoadCacheConfig(configPath)
	if !errors.Is(err, ErrInvalidCacheConfig) {
		t.Fatalf("expected invalid config error, got %v", err)
	}
}

func TestCacheIndexReadWriteRoundTripAndRejectsEscapingPaths(t *testing.T) {
	t.Parallel()

	// Given
	cache := newTestCache(t, testNow())
	index := emptyCacheIndex()
	entry := seedCacheEntry(
		t,
		cache,
		&index,
		"artifact",
		"payload",
		checksumString("payload"),
		testNow(),
	)

	// When
	if err := cache.writeIndex(index); err != nil {
		t.Fatalf("expected index write, got error: %v", err)
	}
	// Then
	if _, err := os.Stat(cache.IndexPath() + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected temporary index file to be absent, got %v", err)
	}

	read, err := cache.readIndex()
	if err != nil {
		t.Fatalf("expected index read, got error: %v", err)
	}
	if read.Entries["artifact"].DownloadPath != entry.DownloadPath {
		t.Fatalf(
			"expected download path %q, got %q",
			entry.DownloadPath,
			read.Entries["artifact"].DownloadPath,
		)
	}

	// Given
	malicious := `{
		"version":2,
		"entries":{
			"bad":{
				"identity":"sha256:abc",
				"downloadPath":"../escape"
			}
		}
	}`
	if err := os.WriteFile(cache.IndexPath(), []byte(malicious), filePerm); err != nil {
		t.Fatalf("failed to write malicious index: %v", err)
	}
	// When
	_, err = cache.readIndex()
	// Then
	if err == nil || !strings.Contains(err.Error(), "must stay within") {
		t.Fatalf("expected containment error, got %v", err)
	}
}

func TestCacheKeyFor(t *testing.T) {
	t.Parallel()

	shaA := "sha256:" + strings.Repeat("a", 64)
	shaB := "sha256:" + strings.Repeat("b", 64)
	repo := "https://example.com/repo.git"
	tests := []struct {
		name              string
		first, second     Locator
		idFirst, idSecond string
		wantSame          bool
	}{
		{
			"same identity deduplicates",
			Locator{URL: "https://example.com/a"},
			Locator{URL: "https://mirror.example.com/a"},
			shaA, shaA, true,
		},
		{
			"different identities stay distinct",
			Locator{URL: "https://example.com/a"},
			Locator{URL: "https://example.com/a"},
			shaA, shaB, false,
		},
		{
			"unidentified content keys on location",
			Locator{URL: "https://example.com/a"},
			Locator{URL: "https://example.com/b"},
			"", "", false,
		},
		{
			"refs of one repository stay distinct",
			Locator{URL: repo, Ref: "v1"},
			Locator{URL: repo, Ref: "v2"},
			"", "", false,
		},
		{
			"ref field and URL suffix agree", ArtifactSpec{URL: repo, Ref: "v1"}.Locator(),
			ArtifactSpec{URL: repo + "@v1"}.Locator(), "", "", true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			// When
			first := cacheKeyFor(test.idFirst, test.first, "a")
			second := cacheKeyFor(test.idSecond, test.second, "a")

			// Then
			if (first == second) != test.wantSame {
				t.Fatalf("keys %q and %q, want same=%v", first, second, test.wantSame)
			}
		})
	}
}

func TestCacheCleanRemovesStaleEntriesAndKeepsRecentEntries(t *testing.T) {
	t.Parallel()

	// Given
	now := testNow()
	cache := newTestCache(t, now)
	writeTestCacheConfig(t, cache, 10)
	index := emptyCacheIndex()
	stale := seedCacheEntry(
		t,
		cache,
		&index,
		"stale",
		"old",
		checksumString("old"),
		now.AddDate(0, 0, -30),
	)
	stale.ResourceIDs = []string{"presets/aws"}
	index.Entries["stale"] = stale
	recent := seedCacheEntry(
		t,
		cache,
		&index,
		"recent",
		"new",
		checksumString("new"),
		now.AddDate(0, 0, -1),
	)
	recent.ResourceIDs = []string{"presets/azure"}
	index.Entries["recent"] = recent
	writeTestIndex(t, cache, index)

	// When
	summary, err := cache.Clean(unlockedContext(t), CleanOptions{})
	if err != nil {
		t.Fatalf("expected clean to succeed, got %v", err)
	}

	// Then
	if summary.Mode != CleanupModeStale || summary.RemovedEntries != 1 {
		t.Fatalf("unexpected cleanup summary: %+v", summary)
	}
	if _, err := os.Stat(cache.entryDir("stale")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stale entry to be removed, got %v", err)
	}
	if _, err := os.Stat(cache.entryDir("recent")); err != nil {
		t.Fatalf("expected recent entry to remain, got %v", err)
	}
	read, err := cache.readIndex()
	if err != nil {
		t.Fatalf("failed to read index: %v", err)
	}
	if _, ok := read.Entries["stale"]; ok {
		t.Fatal("expected stale metadata to be removed")
	}
	if _, ok := read.Entries["recent"]; !ok {
		t.Fatal("expected recent metadata to remain")
	}
}

func TestCacheCleanDryRunDoesNotMutateFilesOrMetadata(t *testing.T) {
	t.Parallel()

	// Given
	now := testNow()
	cache := newTestCache(t, now)
	writeTestCacheConfig(t, cache, 1)
	index := emptyCacheIndex()
	seedCacheEntry(
		t,
		cache,
		&index,
		"stale",
		"old",
		checksumString("old"),
		now.AddDate(0, 0, -10),
	)
	writeTestIndex(t, cache, index)

	// When
	summary, err := cache.Clean(unlockedContext(t), CleanOptions{DryRun: true})
	if err != nil {
		t.Fatalf("expected dry-run clean to succeed, got %v", err)
	}

	// Then
	if !summary.DryRun || summary.RemovedEntries != 1 {
		t.Fatalf("unexpected dry-run summary: %+v", summary)
	}
	if _, err := os.Stat(cache.entryDir("stale")); err != nil {
		t.Fatalf("expected dry-run to keep files, got %v", err)
	}
	read, err := cache.readIndex()
	if err != nil {
		t.Fatalf("failed to read index: %v", err)
	}
	if !read.LastCleanup.Equal(index.LastCleanup) {
		t.Fatalf("expected dry-run to preserve last cleanup, got %s", read.LastCleanup)
	}
	if _, ok := read.Entries["stale"]; !ok {
		t.Fatal("expected dry-run to keep metadata")
	}
}

func TestCacheCleanInvalidRemovesChecksumMismatches(t *testing.T) {
	t.Parallel()

	// Given
	cache := newTestCache(t, testNow())
	index := emptyCacheIndex()
	seedCacheEntry(t, cache, &index, "good", "good", checksumString("good"), testNow())
	seedCacheEntry(t, cache, &index, "bad", "bad", checksumString("expected"), testNow())
	writeTestIndex(t, cache, index)

	// When
	summary, err := cache.Clean(unlockedContext(t), CleanOptions{Mode: CleanupModeInvalid})
	if err != nil {
		t.Fatalf("expected invalid clean to succeed, got %v", err)
	}

	// Then
	if summary.Mode != CleanupModeInvalid ||
		summary.RemovedEntries != 1 ||
		summary.InvalidEntries != 1 {
		t.Fatalf("unexpected invalid cleanup summary: %+v", summary)
	}
	if _, err := os.Stat(cache.entryDir("bad")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected invalid entry to be removed, got %v", err)
	}
	if _, err := os.Stat(cache.entryDir("good")); err != nil {
		t.Fatalf("expected valid entry to remain, got %v", err)
	}
}

func TestCacheCleanAllWipesCacheContentsAndResetsMetadata(t *testing.T) {
	t.Parallel()

	// Given
	cache := newTestCache(t, testNow())
	index := emptyCacheIndex()
	seedCacheEntry(
		t,
		cache,
		&index,
		"artifact",
		"payload",
		checksumString("payload"),
		testNow(),
	)
	writeTestIndex(t, cache, index)
	unexpected := filepath.Join(
		cache.artifactsRoot(),
		"unexpected",
		"file",
	)
	if err := os.MkdirAll(filepath.Dir(unexpected), dirPerm); err != nil {
		t.Fatalf("failed to create unexpected entry: %v", err)
	}
	if err := os.WriteFile(unexpected, []byte("orphan"), filePerm); err != nil {
		t.Fatalf("failed to write unexpected entry: %v", err)
	}
	partialDownload := filepath.Join(cache.stagingRoot(), ".tmp-partial", "download.bin")
	if err := os.MkdirAll(filepath.Dir(partialDownload), dirPerm); err != nil {
		t.Fatalf("failed to create partial download directory: %v", err)
	}
	if err := os.WriteFile(partialDownload, []byte("partial"), filePerm); err != nil {
		t.Fatalf("failed to write partial download: %v", err)
	}
	rootUnexpected := filepath.Join(cache.root, "orphan-root")
	if err := os.WriteFile(rootUnexpected, []byte("root-orphan"), filePerm); err != nil {
		t.Fatalf("failed to write root-level unexpected content: %v", err)
	}

	// When
	summary, err := cache.Clean(unlockedContext(t), CleanOptions{Mode: CleanupModeAll})
	if err != nil {
		t.Fatalf("expected full clean to succeed, got %v", err)
	}

	// Then
	if summary.Mode != CleanupModeAll || summary.RemovedEntries != 2 {
		t.Fatalf("unexpected full cleanup summary: %+v", summary)
	}
	if _, err := os.Stat(cache.artifactsRoot()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected artifact tree to be removed, got %v", err)
	}
	if _, err := os.Stat(cache.stagingRoot()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected downloads tree to be removed, got %v", err)
	}
	if _, err := os.Stat(rootUnexpected); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected root-level unexpected content to be removed, got %v", err)
	}
	read, err := cache.readIndex()
	if err != nil {
		t.Fatalf("failed to read index: %v", err)
	}
	if len(read.Entries) != 0 {
		t.Fatalf("expected metadata reset, got %+v", read.Entries)
	}
	if _, err := os.Stat(cache.configPath); err != nil {
		t.Fatalf("expected cache configuration to be preserved, got %v", err)
	}
}

func TestCacheListReportsRelativePathsAndANullChecksumWhenUndeclared(t *testing.T) {
	t.Parallel()

	// Given
	cache := newTestCache(t, testNow())
	index := emptyCacheIndex()
	seedCacheEntry(t, cache, &index, "git", "repo", "", testNow())
	writeTestIndex(t, cache, index)

	// When
	entries, err := cache.List(unlockedContext(t))
	if err != nil {
		t.Fatalf("expected list to succeed, got %v", err)
	}
	encoded, err := json.Marshal(entries)
	// Then
	if err != nil {
		t.Fatalf("encode entries: %v", err)
	}
	if !strings.Contains(string(encoded), `"sha256":null,"path":"artifacts/git"`) {
		t.Fatalf("expected a null checksum and a relative path, got %s", encoded)
	}
}

func TestCacheCleanPreviewsTheRealRunOnADamagedIndex(t *testing.T) {
	t.Parallel()

	// Given
	cache := newTestCache(t, testNow())
	index := emptyCacheIndex()
	seedCacheEntry(t, cache, &index, "artifact", "payload", checksumString("payload"), testNow())
	if err := os.WriteFile(cache.IndexPath(), []byte("{not json"), filePerm); err != nil {
		t.Fatalf("damage index: %v", err)
	}
	summaries := make([]CleanSummary, 0, 3)

	// When
	for _, opts := range []CleanOptions{
		{DryRun: true},
		{Mode: CleanupModeAll, DryRun: true},
		{Mode: CleanupModeAll},
	} {
		summary, err := cache.Clean(unlockedContext(t), opts)
		if err != nil {
			t.Fatalf("clean %+v: %v", opts, err)
		}
		summaries = append(summaries, summary)
	}

	// Then
	if summaries[0].RemovedEntries != 0 {
		t.Errorf("stale preview removes %d entries, want 0", summaries[0].RemovedEntries)
	}
	if summaries[1].RemovedEntries != 1 || summaries[2].RemovedEntries != 1 {
		t.Errorf("full clean preview and run remove %d and %d entries, want 1 each",
			summaries[1].RemovedEntries, summaries[2].RemovedEntries)
	}
}

func TestCacheDiagnoseReportsChecksumMismatchAndUnexpectedPaths(t *testing.T) {
	t.Parallel()

	// Given
	now := testNow()
	cache := newTestCache(t, now)
	writeTestCacheConfig(t, cache, 5)
	index := emptyCacheIndex()
	seedCacheEntry(t, cache, &index, "valid", "valid", checksumString("valid"), now)
	seedCacheEntry(
		t,
		cache,
		&index,
		"invalid",
		"invalid",
		checksumString("expected"),
		now.AddDate(0, 0, -10),
	)
	writeTestIndex(t, cache, index)
	unexpected := filepath.Join(
		cache.artifactsRoot(),
		"unexpected",
		"linux_amd64",
		"orphan",
		"file",
	)
	if err := os.MkdirAll(filepath.Dir(unexpected), dirPerm); err != nil {
		t.Fatalf("failed to create unexpected entry: %v", err)
	}
	if err := os.WriteFile(unexpected, []byte("orphan"), filePerm); err != nil {
		t.Fatalf("failed to write unexpected entry: %v", err)
	}

	// When
	report := cache.Diagnose(unlockedContext(t))

	// Then
	if report.ConfigError != "" || report.IndexError != "" {
		t.Fatalf(
			"expected clean diagnostic read, got config=%q index=%q",
			report.ConfigError,
			report.IndexError,
		)
	}
	if report.ArtifactCount != 2 || report.InvalidArtifacts != 1 || report.StaleCandidates != 1 {
		t.Fatalf("unexpected diagnostic counts: %+v", report)
	}
	statuses := map[string]string{}
	for _, entry := range report.Entries {
		statuses[entry.ID] = entry.IntegrityStatus
	}
	if statuses["valid"] != integrityStatusOK {
		t.Fatalf("expected valid entry to be ok, got %q", statuses["valid"])
	}
	if statuses["invalid"] != integrityStatusMismatch {
		t.Fatalf("expected invalid entry mismatch, got %q", statuses["invalid"])
	}
	expectedUnexpected := filepath.ToSlash(filepath.Join(
		artifactsDirName,
		"unexpected",
	))
	if len(report.UnexpectedPaths) != 1 || report.UnexpectedPaths[0] != expectedUnexpected {
		t.Fatalf("expected unexpected entry root, got %+v", report.UnexpectedPaths)
	}
}

func TestCacheDiagnoseContinuesWhenOneEntryHasInvalidPath(t *testing.T) {
	t.Parallel()

	// Given
	now := testNow()
	cache := newTestCache(t, now)
	index := emptyCacheIndex()
	seedCacheEntry(t, cache, &index, "valid", "valid", checksumString("valid"), now)
	index.Entries["bad"] = cacheIndexEntry{
		ResourceIDs:  []string{"bad-resource"},
		Identity:     "sha256:" + checksumString("bad"),
		Sha256:       checksumString("bad"),
		DownloadPath: "../escape",
		LastUsedAt:   now,
	}
	writeTestIndex(t, cache, index)

	// When
	report := cache.Diagnose(unlockedContext(t))

	// Then
	if report.IndexError != "" {
		t.Fatalf("expected diagnostics to continue past bad entry, got %q", report.IndexError)
	}
	if report.ArtifactCount != 1 || report.InvalidArtifacts != 1 {
		t.Fatalf("unexpected diagnostic counts: %+v", report)
	}
	statuses := map[string]string{}
	for _, entry := range report.Entries {
		statuses[entry.ID] = entry.IntegrityStatus
	}
	if statuses["valid"] != integrityStatusOK {
		t.Fatalf("expected valid entry to be ok, got %q", statuses["valid"])
	}
	if statuses["bad"] != integrityStatusReadError {
		t.Fatalf("expected bad entry read error, got %q", statuses["bad"])
	}
}

// unlockedContext carries a locker that never locks, for tests that do not
// coordinate launcher processes and must not create lock files below the
// user's home directory.
func unlockedContext(t *testing.T) context.Context {
	t.Helper()

	return locking.NewContext(t.Context(), locking.NewDisabledLocker())
}

// lockingContext carries an operating system locker, which keeps its lock
// files below a temporary home directory.
func lockingContext(t *testing.T) context.Context {
	t.Helper()
	t.Setenv("HOME", t.TempDir())

	return locking.NewContext(t.Context(), locking.NewOSLocker())
}

func holdCache(t *testing.T, cache *Cache, command string) {
	t.Helper()

	if err := os.MkdirAll(cache.Root(), dirPerm); err != nil {
		t.Fatalf("failed to create cache root: %v", err)
	}
	holder := locking.NewOSLocker()
	holder.SetCommand(command)
	handle, err := holder.Lock(t.Context(), cache.Root(), locking.Exclusive)
	if err != nil {
		t.Fatalf("failed to lock the cache: %v", err)
	}
	t.Cleanup(func() { _ = handle.Release() })
}

func writeCacheMarker(t *testing.T, cache *Cache) string {
	t.Helper()

	if err := os.MkdirAll(cache.Root(), dirPerm); err != nil {
		t.Fatalf("failed to create cache root: %v", err)
	}
	marker := filepath.Join(cache.Root(), ".dirmutex.exclusive")
	if err := os.WriteFile(marker, nil, filePerm); err != nil {
		t.Fatalf("failed to write marker: %v", err)
	}

	return marker
}

//nolint:paralleltest // sets HOME for the lock files.
func TestCacheLockStatusNamesTheHoldersOfThisVersion(t *testing.T) {
	// Given
	ctx := lockingContext(t)
	cache := newTestCache(t, testNow())
	holdCache(t, cache, "exasol deploy")

	// When
	status := cache.lockStatus(ctx)

	// Then
	if !status.Locked || len(status.Holders) != 1 || status.Holders[0].Command != "exasol deploy" {
		t.Fatalf("expected the cache held by `exasol deploy`, got %+v", status)
	}
}

//nolint:paralleltest // sets HOME for the lock files.
func TestCacheClearOlderVersionLocksRemovesTheMarker(t *testing.T) {
	// Given
	ctx := lockingContext(t)
	cache := newTestCache(t, testNow())
	marker := writeCacheMarker(t, cache)
	status := cache.lockStatus(ctx)
	if !status.Locked || status.MarkerPath != marker {
		t.Fatalf("expected the marker in the lock status, got %+v", status)
	}

	// When
	removed, err := cache.ClearOlderVersionLocks(ctx)

	// Then
	if err != nil || !removed {
		t.Fatalf("expected the marker to be removed, got %t, %v", removed, err)
	}
	status = cache.lockStatus(ctx)
	if status.Locked || status.Error != "" {
		t.Fatalf("expected unlocked cache, got %+v", status)
	}
}

//nolint:paralleltest // sets HOME for the lock files.
func TestCacheClearOlderVersionLocksReportsAMissingCacheAsUnlocked(t *testing.T) {
	// Given
	ctx := lockingContext(t)
	cache := newTestCache(t, testNow())

	// When
	removed, err := cache.ClearOlderVersionLocks(ctx)

	// Then
	if err != nil || removed {
		t.Fatalf("expected nothing to remove, got %t, %v", removed, err)
	}
	if _, statErr := os.Stat(cache.Root()); !os.IsNotExist(statErr) {
		t.Fatalf("expected the cache root not to be created, got %v", statErr)
	}
}

//nolint:paralleltest // sets HOME for the lock files.
func TestCacheLockContentionNamesTheHolders(t *testing.T) {
	// Given
	ctx := lockingContext(t)
	cache := newTestCache(t, testNow())
	holdCache(t, cache, "exasol deploy")
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()

	// When
	_, err := cache.Clean(waitCtx, CleanOptions{})

	// Then
	inUse, ok := errors.AsType[*locking.InUseError](err)
	if !ok {
		t.Fatalf("expected an in-use error, got %v", err)
	}
	if len(inUse.Holders) != 1 || inUse.Holders[0].Command != "exasol deploy" {
		t.Fatalf("expected `exasol deploy` as the holder, got %+v", inUse.Holders)
	}
	if !strings.HasPrefix(err.Error(), "resource cache: ") {
		t.Fatalf("expected the error to name the cache, got %v", err)
	}
}

//nolint:paralleltest // sets HOME for the lock files.
func TestCacheLockOfAnOlderVersionNamesTheUnlockCommand(t *testing.T) {
	// Given
	ctx := lockingContext(t)
	cache := newTestCache(t, testNow())
	marker := writeCacheMarker(t, cache)
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()

	// When
	_, err := cache.List(waitCtx)

	// Then
	if _, ok := errors.AsType[*locking.OlderVersionError](err); !ok {
		t.Fatalf("expected an older-version error, got %v", err)
	}
	if !strings.Contains(err.Error(), marker) ||
		!strings.Contains(err.Error(), "`exasol cache unlock`") {
		t.Fatalf("expected the marker and unlock command, got %v", err)
	}
}

//nolint:paralleltest // sets HOME for the lock files.
func TestCacheMutationsAreSerialized(t *testing.T) {
	// Given a cache operation in progress
	ctx := lockingContext(t)
	cache := newTestCache(t, testNow())
	inside := make(chan struct{})
	leave := make(chan struct{})
	done := make(chan error)
	go func() {
		done <- cache.withExclusiveLock(ctx, func() error {
			close(inside)
			<-leave

			return nil
		})
	}()
	<-inside

	// When another launcher's cache operation starts
	other := locking.NewContext(t.Context(), locking.NewOSLocker())
	entered := make(chan struct{})
	go func() {
		done <- cache.withExclusiveLock(other, func() error {
			close(entered)

			return nil
		})
	}()

	// Then it proceeds only after the first one finished
	select {
	case <-entered:
		t.Fatal("expected the second operation to wait")
	case <-time.After(300 * time.Millisecond):
	}
	close(leave)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatalf("expected both operations to succeed, got %v", err)
		}
	}
}

func newTestCache(t *testing.T, now time.Time) *Cache {
	t.Helper()

	clk := &testClock{now: now}
	root := filepath.Join(t.TempDir(), "cache")
	configPath := filepath.Join(t.TempDir(), "config", cacheConfigFileName)

	return newCacheWithClock(root, configPath, clk.Now)
}

func writeTestCacheConfig(t *testing.T, cache *Cache, retentionDays int) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(cache.configPath), dirPerm); err != nil {
		t.Fatalf("failed to create config directory: %v", err)
	}
	content := "retention_days: " + strconv.Itoa(retentionDays) + "\n"
	if err := os.WriteFile(cache.configPath, []byte(content), filePerm); err != nil {
		t.Fatalf("failed to write cache config: %v", err)
	}
}

func writeTestIndex(t *testing.T, cache *Cache, index cacheIndex) {
	t.Helper()

	if err := cache.writeIndex(index); err != nil {
		t.Fatalf("failed to write cache index: %v", err)
	}
}

func seedCacheEntry(
	t *testing.T,
	cache *Cache,
	index *cacheIndex,
	artifactID, content, expectedSha string,
	lastUsedAt time.Time,
) cacheIndexEntry {
	t.Helper()

	artifactPath := filepath.Join(cache.entryDir(artifactID), "artifact.bin")
	if err := os.MkdirAll(filepath.Dir(artifactPath), dirPerm); err != nil {
		t.Fatalf("failed to create artifact directory: %v", err)
	}
	if err := os.WriteFile(artifactPath, []byte(content), filePerm); err != nil {
		t.Fatalf("failed to write artifact: %v", err)
	}

	entry := cacheIndexEntry{
		ResourceIDs:  []string{"resource"},
		URL:          "https://example.com/" + artifactID,
		Identity:     "sha256:" + expectedSha,
		Sha256:       expectedSha,
		DownloadPath: "artifact.bin",
		CreatedAt:    lastUsedAt.Add(-time.Hour),
		LastUsedAt:   lastUsedAt,
		SizeBytes:    int64(len(content)),
	}
	index.Entries[artifactID] = entry

	return entry
}

func checksumString(content string) string {
	sum := sha256.Sum256([]byte(content))

	return hex.EncodeToString(sum[:])
}

func testNow() time.Time {
	return time.Date(2026, 6, 8, 12, 0, 0, 0, time.UTC)
}
