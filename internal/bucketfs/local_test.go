// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestLocalBackend(t *testing.T, bucket Bucket) (*LocalBackend, string) {
	t.Helper()

	dataDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dataDir, "bucketfs", "bfsdefault"), 0o750))

	return NewLocalBackend(dataDir, bucket, func(string) error { return nil }), dataDir
}

func put(t *testing.T, backend Backend, path, content string) {
	t.Helper()

	require.NoError(t, backend.Put(
		context.Background(), path, strings.NewReader(content), int64(len(content)),
	))
}

func TestLocalBackendPutCreatesAMissingBucketDirectory(t *testing.T) {
	t.Parallel()

	// Given a data directory without the default bucket directory
	backend, dataDir := newTestLocalBackend(t, DefaultBucketID())

	// When a file is uploaded into a subdirectory
	put(t, backend, "vs/adapter.jar", "jar")

	// Then the file is stored where the database finds the bucket
	stored := filepath.Join(dataDir, "bucketfs", "bfsdefault", "default", "vs", "adapter.jar")
	content, err := os.ReadFile(stored)
	require.NoError(t, err)
	assert.Equal(t, "jar", string(content))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(stored)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
		dirInfo, err := os.Stat(filepath.Dir(stored))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o755), dirInfo.Mode().Perm())
	}
}

func TestLocalBackendPutReplacesAnExistingFile(t *testing.T) {
	t.Parallel()

	// Given
	backend, _ := newTestLocalBackend(t, DefaultBucketID())
	put(t, backend, "a.txt", "old")

	// When
	put(t, backend, "a.txt", "new")

	// Then
	var content bytes.Buffer
	require.NoError(t, backend.Get(context.Background(), "a.txt", &content))
	assert.Equal(t, "new", content.String())
}

func TestLocalBackendPutRefusesToReplaceADirectory(t *testing.T) {
	t.Parallel()

	// Given
	backend, _ := newTestLocalBackend(t, DefaultBucketID())
	put(t, backend, "vs/a.jar", "jar")

	// When
	err := backend.Put(context.Background(), "vs", strings.NewReader("x"), 1)

	// Then
	require.Error(t, err)
	paths, listErr := backend.List(context.Background())
	require.NoError(t, listErr)
	assert.Equal(t, []string{"vs/a.jar"}, paths)
}

func TestLocalBackendPutLeavesNoTemporaryFileOnFailure(t *testing.T) {
	t.Parallel()

	// Given an upload whose context is already cancelled
	backend, dataDir := newTestLocalBackend(t, DefaultBucketID())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// When
	err := backend.Put(ctx, "a.txt", strings.NewReader("content"), 7)

	// Then nothing is stored in the bucket
	require.ErrorIs(t, err, context.Canceled)
	entries, readErr := os.ReadDir(filepath.Join(dataDir, "bucketfs", "bfsdefault", "default"))
	require.NoError(t, readErr)
	assert.Empty(t, entries)
}

func TestLocalBackendListReturnsSortedFilesOnly(t *testing.T) {
	t.Parallel()

	// Given files in nested directories and an empty directory
	backend, dataDir := newTestLocalBackend(t, DefaultBucketID())
	put(t, backend, "b.txt", "b")
	put(t, backend, "a/z.txt", "z")
	put(t, backend, "a/b/c.txt", "c")
	require.NoError(t, os.MkdirAll(
		filepath.Join(dataDir, "bucketfs", "bfsdefault", "default", "empty"), 0o750,
	))

	// When
	paths, err := backend.List(context.Background())

	// Then
	require.NoError(t, err)
	assert.Equal(t, []string{"a/b/c.txt", "a/z.txt", "b.txt"}, paths)
}

func TestLocalBackendListOfAMissingBucketIsEmpty(t *testing.T) {
	t.Parallel()

	// Given
	backend, _ := newTestLocalBackend(t, Bucket{Service: "bfsdefault", Name: "missing"})

	// When
	paths, err := backend.List(context.Background())

	// Then
	require.NoError(t, err)
	assert.Empty(t, paths)
}

func TestLocalBackendGetAndDeleteReportMissingFiles(t *testing.T) {
	t.Parallel()

	// Given a bucket with a directory but no file at the requested paths
	backend, _ := newTestLocalBackend(t, DefaultBucketID())
	put(t, backend, "vs/a.jar", "jar")

	for _, path := range []string{"missing.txt", "vs"} {
		// When
		getErr := backend.Get(context.Background(), path, &bytes.Buffer{})
		deleteErr := backend.Delete(context.Background(), path)

		// Then
		require.ErrorIs(t, getErr, ErrNotFound, path)
		require.ErrorIs(t, deleteErr, ErrNotFound, path)
	}
}

func TestLocalBackendDeleteRemovesTheFile(t *testing.T) {
	t.Parallel()

	// Given
	backend, _ := newTestLocalBackend(t, DefaultBucketID())
	put(t, backend, "a.txt", "a")
	put(t, backend, "b.txt", "b")

	// When
	require.NoError(t, backend.Delete(context.Background(), "a.txt"))

	// Then
	paths, err := backend.List(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"b.txt"}, paths)
}

func TestUploadFileRejectsDirectoriesAndMissingFiles(t *testing.T) {
	t.Parallel()

	// Given
	backend, _ := newTestLocalBackend(t, DefaultBucketID())
	directory := t.TempDir()

	for _, source := range []string{directory, filepath.Join(directory, "missing.jar")} {
		// When
		err := UploadFile(context.Background(), backend, source, "a.jar")

		// Then
		require.Error(t, err)
		assert.Contains(t, err.Error(), source)
	}
	paths, err := backend.List(context.Background())
	require.NoError(t, err)
	assert.Empty(t, paths)
}

func TestUploadAndDownloadFileRoundTrip(t *testing.T) {
	t.Parallel()

	// Given
	backend, _ := newTestLocalBackend(t, DefaultBucketID())
	work := t.TempDir()
	source := filepath.Join(work, "source.bin")
	require.NoError(t, os.WriteFile(source, []byte("payload"), 0o600))

	// When the file is uploaded and downloaded into a directory
	require.NoError(t, UploadFile(context.Background(), backend, source, "lib/x.bin"))
	target, err := DownloadFile(context.Background(), backend, "lib/x.bin", work)

	// Then the download keeps the base name and the content
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(work, "x.bin"), target)
	content, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "payload", string(content))
}

func TestDownloadFileOfAMissingFileLeavesTheTargetUnchanged(t *testing.T) {
	t.Parallel()

	// Given an existing local file
	backend, _ := newTestLocalBackend(t, DefaultBucketID())
	work := t.TempDir()
	target := filepath.Join(work, "keep.txt")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o600))

	// When a missing bucket file is downloaded over it
	_, err := DownloadFile(context.Background(), backend, "missing.txt", target)

	// Then the local file and directory are unchanged
	require.ErrorIs(t, err, ErrNotFound)
	content, readErr := os.ReadFile(target)
	require.NoError(t, readErr)
	assert.Equal(t, "keep", string(content))
	entries, readErr := os.ReadDir(work)
	require.NoError(t, readErr)
	assert.Len(t, entries, 1)
}

func TestLocalBackendKeepsOperationsWithinBucket(t *testing.T) {
	t.Parallel()

	// Given one in-bucket link and one link to a sibling directory
	backend, dataDir := newTestLocalBackend(t, DefaultBucketID())
	put(t, backend, "data/file.txt", "inside")
	bucket := bucketDir(dataDir)
	sibling := filepath.Join(filepath.Dir(bucket), "sibling")
	require.NoError(t, os.Mkdir(sibling, 0o700))
	sentinel := filepath.Join(sibling, "file.txt")
	require.NoError(t, os.WriteFile(sentinel, []byte("outside"), 0o600))
	requireSymlink(t, "data", filepath.Join(bucket, "inside"))
	requireSymlink(t, filepath.Join("..", "sibling"), filepath.Join(bucket, "outside"))

	// When reading and mutating paths through those links
	ctx := context.Background()
	var result bytes.Buffer
	require.NoError(t, backend.Get(ctx, "inside/file.txt", &result))
	readErr := backend.Get(ctx, "outside/file.txt", &result)
	putErr := backend.Put(ctx, "outside/file.txt", strings.NewReader("new"), 3)
	deleteErr := backend.Delete(ctx, "outside/file.txt")

	// Then legitimate data remains readable and the sibling stays untouched
	assert.Equal(t, "inside", result.String())
	require.Error(t, readErr)
	require.Error(t, putErr)
	require.Error(t, deleteErr)
	content, err := os.ReadFile(sentinel)
	require.NoError(t, err)
	assert.Equal(t, "outside", string(content))
}

func TestLocalBackendRefusesLinkedBucketAncestor(t *testing.T) {
	t.Parallel()

	// Given a bucket whose service directory is a symbolic link
	dataDir := t.TempDir()
	root := filepath.Join(dataDir, "bucketfs")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "other", DefaultBucket), 0o700))
	requireSymlink(t, "other", filepath.Join(root, DefaultService))
	backend := NewLocalBackend(dataDir, DefaultBucketID(), nil)

	// When the user lists the bucket or attempts an upload
	ctx := context.Background()
	_, listErr := backend.List(ctx)
	putErr := backend.Put(ctx, "file.txt", strings.NewReader("test"), 4)

	// Then the launcher refuses the link and writes nothing to the other bucket
	require.Error(t, listErr)
	require.Error(t, putErr)
	entries, err := os.ReadDir(filepath.Join(root, "other", DefaultBucket))
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func requireSymlink(t *testing.T, target, link string) {
	t.Helper()

	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic links unavailable: %v", err)
		}
		require.NoError(t, err)
	}
}
