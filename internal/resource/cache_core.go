// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/exasol/exasol-personal/internal/locking"
)

// This timeout should be long enough for another launcher to download and
// extract whatever resource it is going to use.
const acquireTimeout = 5 * time.Minute

type cacheIndex struct {
	Version     int                        `json:"version"`
	LastCleanup time.Time                  `json:"lastCleanupAt,omitzero"`
	Entries     map[string]cacheIndexEntry `json:"entries"`
}

// Presentation is excluded because one content identity may have several views.
type cacheIndexEntry struct {
	// Content-addressed entries may be shared by several resource IDs.
	ResourceIDs  []string  `json:"resourceIds"`
	URL          string    `json:"url"`
	Identity     string    `json:"identity"`
	Sha256       string    `json:"sha256,omitempty"`
	DownloadPath string    `json:"downloadPath,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	LastUsedAt   time.Time `json:"lastUsedAt"`
	SizeBytes    int64     `json:"sizeBytes"`
}

func (c *Cache) entryDir(key string) string {
	return filepath.Join(c.artifactsRoot(), key)
}

func (c *Cache) artifactFile(entryID string, entry cacheIndexEntry) string {
	if strings.TrimSpace(entry.DownloadPath) == "" {
		return ""
	}

	return filepath.Join(c.entryDir(entryID), entry.DownloadPath)
}

type integrityCheck struct {
	Status string
	Actual string
	Error  string
}

func (c *Cache) artifactsRoot() string {
	return filepath.Join(c.root, artifactsDirName)
}

func (c *Cache) stagingRoot() string {
	return filepath.Join(c.root, stagingDirName)
}

// Partial entries must stay outside committed cache paths.
func (c *Cache) newStagingDir() (string, error) {
	if err := os.MkdirAll(c.stagingRoot(), dirPerm); err != nil {
		return "", err
	}

	return os.MkdirTemp(c.stagingRoot(), "entry-")
}

// Renames keep each staged item atomic.
func (*Cache) commitStaged(stagingDir, entryDir string) error {
	if err := os.MkdirAll(filepath.Dir(entryDir), dirPerm); err != nil {
		return err
	}
	if _, err := os.Stat(entryDir); errors.Is(err, os.ErrNotExist) {
		return os.Rename(stagingDir, entryDir)
	}

	staged, err := os.ReadDir(stagingDir)
	if err != nil {
		return err
	}
	for _, item := range staged {
		target := filepath.Join(entryDir, item.Name())
		if err := os.RemoveAll(target); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(stagingDir, item.Name()), target); err != nil {
			return err
		}
	}

	return nil
}

const unlockCacheCommand = "exasol cache unlock"

// ClearOlderVersionLocks removes the cache lock that an older launcher
// version left and reports whether it removed one. It fails with an in-use
// error while a launcher of this version uses the cache.
func (c *Cache) ClearOlderVersionLocks(ctx context.Context) (bool, error) {
	removed, err := locking.FromContext(ctx).ClearOlderVersionLocks(c.root)
	if _, missing := errors.AsType[*locking.MissingDirectoryError](err); missing {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("resource cache: %w", err)
	}

	return removed, nil
}

func (c *Cache) lockStatus(ctx context.Context) CacheLockStatus {
	status := CacheLockStatus{}
	info, err := os.Stat(c.root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return status
		}
		status.Error = err.Error()

		return status
	}
	status.CacheExists = true
	if !info.IsDir() {
		status.Error = c.root + " is not a directory"
		return status
	}

	state, err := locking.FromContext(ctx).Inspect(c.root)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.Locked = state.InUse || state.MarkerPath != ""
	status.Holders = state.Holders
	status.MarkerPath = state.MarkerPath

	return status
}

func (c *Cache) withExclusiveLock(ctx context.Context, function func() error) error {
	if err := os.MkdirAll(c.root, dirPerm); err != nil {
		return err
	}

	waitCtx, cancel := context.WithTimeout(ctx, acquireTimeout)
	defer cancel()
	handle, err := locking.FromContext(ctx).Lock(
		waitCtx, c.root, locking.Exclusive, locking.UnlockCommand(unlockCacheCommand),
	)
	if err != nil {
		return cacheLockError(err)
	}
	err = function()

	return errors.Join(err, handle.Release())
}

func cacheLockError(err error) error {
	_, inUse := errors.AsType[*locking.InUseError](err)
	_, olderVersion := errors.AsType[*locking.OlderVersionError](err)
	_, noLockSupport := errors.AsType[*locking.NoLockSupportError](err)
	if inUse || olderVersion || noLockSupport {
		return fmt.Errorf("resource cache: %w", err)
	}

	return err
}

func emptyCacheIndex() cacheIndex {
	return cacheIndex{
		Version: cacheIndexVersion,
		Entries: map[string]cacheIndexEntry{},
	}
}

func (c *Cache) readIndex() (cacheIndex, error) {
	index, exists, err := c.readIndexRaw()
	if err != nil || !exists {
		return index, err
	}
	if index.Version < cacheIndexVersion {
		return index, c.wipeCacheContents(&index)
	}
	if err := c.validateIndex(index); err != nil {
		return index, err
	}

	return index, nil
}

// DiscardOutdated empties a cache whose index an earlier version wrote and
// reports whether it did.
func (c *Cache) DiscardOutdated(ctx context.Context) (bool, error) {
	// Other index problems surface when the cache is used.
	if index, _, err := c.readIndexRaw(); err == nil && index.Version < cacheIndexVersion {
		return true, c.withExclusiveLock(ctx, func() error {
			_, err := c.readIndex()

			return err
		})
	}

	return false, nil
}

func (c *Cache) readIndexRaw() (cacheIndex, bool, error) {
	index := emptyCacheIndex()
	data, err := os.ReadFile(c.IndexPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return index, false, nil
		}

		return index, false, err
	}
	if err := json.Unmarshal(data, &index); err != nil {
		return index, true, err
	}
	if index.Version == 0 {
		index.Version = cacheIndexVersion
	}
	// Entries of an older index use a layout this version cannot read.
	if index.Version < cacheIndexVersion {
		return cacheIndex{Version: index.Version, Entries: map[string]cacheIndexEntry{}}, true, nil
	}
	if index.Version > cacheIndexVersion {
		return index, true, fmt.Errorf(
			"resource cache was created by a newer version of Exasol Personal"+
				" (index version %d): upgrade Exasol Personal,"+
				" or run `exasol cache clean --all` to discard the cache",
			index.Version,
		)
	}
	if index.Entries == nil {
		index.Entries = map[string]cacheIndexEntry{}
	}

	return index, true, nil
}

func (*Cache) validateIndex(index cacheIndex) error {
	for entryID, entry := range index.Entries {
		if _, err := cleanRelativePath(entry.DownloadPath, "downloadPath"); err != nil {
			return fmt.Errorf("cache entry %q: %w", entryID, err)
		}
	}

	return nil
}

func (c *Cache) writeIndex(index cacheIndex) error {
	if index.Entries == nil {
		index.Entries = map[string]cacheIndexEntry{}
	}
	index.Version = cacheIndexVersion
	if err := os.MkdirAll(c.root, dirPerm); err != nil {
		return err
	}
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(c.root, cacheIndexFileName+".tmp-")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	closed := false
	removeTemp := true
	defer func() {
		if !closed {
			_ = tmpFile.Close()
		}
		if removeTemp {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmpFile.Write(data); err != nil {
		return err
	}
	if err := tmpFile.Chmod(filePerm); err != nil {
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		return err
	}
	if err := tmpFile.Close(); err != nil {
		closed = true
		return err
	}
	closed = true

	if err := os.Rename(tmpPath, c.IndexPath()); err != nil {
		return err
	}
	removeTemp = false

	return nil
}

func verifyStored(path, declaredSha256 string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() || strings.TrimSpace(declaredSha256) == "" {
		return nil
	}

	actual, err := sha256OfFile(path)
	if err != nil {
		return err
	}
	if actual != declaredSha256 {
		return fmt.Errorf("checksum mismatch: expected %s, got %s", declaredSha256, actual)
	}

	return nil
}

func (c *Cache) checkIntegrity(entryID string, entry cacheIndexEntry) integrityCheck {
	artifactPath := c.artifactFile(entryID, entry)
	if artifactPath == "" {
		return integrityCheck{Status: integrityStatusOK}
	}
	info, err := os.Stat(artifactPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return integrityCheck{Status: integrityStatusMissing, Error: err.Error()}
		}

		return integrityCheck{Status: integrityStatusReadError, Error: err.Error()}
	}

	if info.IsDir() || strings.TrimSpace(entry.Sha256) == "" {
		return integrityCheck{Status: integrityStatusOK, Actual: entry.Sha256}
	}

	actual, err := sha256OfFile(artifactPath)
	if err != nil {
		return integrityCheck{Status: integrityStatusReadError, Error: err.Error()}
	}
	if actual != entry.Sha256 {
		return integrityCheck{Status: integrityStatusMismatch, Actual: actual}
	}

	return integrityCheck{Status: integrityStatusOK, Actual: actual}
}

func pathWithinRoot(root, value, field string) (string, error) {
	cleanValue, err := cleanRelativePath(value, field)
	if err != nil {
		return "", err
	}

	return filepath.Join(root, filepath.FromSlash(cleanValue)), nil
}

func cleanRelativePath(value, field string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", nil
	}

	cleanValue := filepath.Clean(filepath.FromSlash(value))
	if cleanValue == "." || cleanValue == ".." || filepath.IsAbs(cleanValue) ||
		strings.HasPrefix(cleanValue, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s %q must stay within cache entry", field, value)
	}

	return filepath.ToSlash(cleanValue), nil
}

func sha256OfFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = file.Close()
	}()

	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}
