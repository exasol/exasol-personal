// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type member struct {
	name     string
	body     string
	mode     os.FileMode
	typeflag byte
	link     string
}

func tarGz(t *testing.T, members []member) []byte {
	t.Helper()

	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for _, entry := range members {
		typeflag := entry.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		require.NoError(t, tarWriter.WriteHeader(&tar.Header{
			Name:     entry.name,
			Mode:     int64(mode),
			Size:     int64(len(entry.body)),
			Typeflag: typeflag,
			Linkname: entry.link,
		}))
		_, err := tarWriter.Write([]byte(entry.body))
		require.NoError(t, err)
	}
	require.NoError(t, tarWriter.Close())
	require.NoError(t, gzipWriter.Close())

	return buffer.Bytes()
}

func zipArchive(t *testing.T, members []member) []byte {
	t.Helper()

	var buffer bytes.Buffer
	zipWriter := zip.NewWriter(&buffer)
	for _, entry := range members {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		mode := os.FileMode(0o644)
		if entry.mode != 0 {
			mode = entry.mode
		}
		header.SetMode(mode)
		writer, err := zipWriter.CreateHeader(header)
		require.NoError(t, err)
		_, err = writer.Write([]byte(entry.body))
		require.NoError(t, err)
	}
	require.NoError(t, zipWriter.Close())

	return buffer.Bytes()
}

func putBytes(backend Backend, path string, content []byte) error {
	return backend.Put(
		context.Background(), path, bytes.NewReader(content), int64(len(content)),
	)
}

func bucketDir(dataDir string) string {
	return filepath.Join(dataDir, "bucketfs", "bfsdefault", "default")
}

func TestArchiveBaseNameRecognizesExtractedFormats(t *testing.T) {
	t.Parallel()

	testCases := map[string]string{
		"lib.tar.gz": "lib", "lib.tgz": "lib", "lib.tar": "lib", "lib.zip": "lib",
		"Lib.TAR.GZ": "Lib", "a.b.zip": "a.b",
	}
	for name, want := range testCases {
		base, _, ok := archiveBaseName(name)
		assert.True(t, ok, name)
		assert.Equal(t, want, base, name)
	}
	for _, name := range []string{"lib.jar", "lib.gz", ".zip", "zip", "lib.tar.bz2"} {
		_, _, ok := archiveBaseName(name)
		assert.False(t, ok, name)
	}
}

func TestLocalBackendExtractsUploadedArchives(t *testing.T) {
	t.Parallel()

	archives := map[string][]byte{
		"lib.tar.gz": tarGz(t, []member{
			{name: "inner/", typeflag: tar.TypeDir, mode: 0o755},
			{name: "inner/a.txt", body: "a"},
			{name: "./inner/run.sh", body: "#!/bin/sh", mode: 0o755},
		}),
		"lib.zip": zipArchive(t, []member{
			{name: "inner/a.txt", body: "a"},
			{name: "inner/run.sh", body: "#!/bin/sh", mode: 0o755},
		}),
	}
	for name, content := range archives {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			backend, dataDir := newTestLocalBackend(t, DefaultBucketID())

			// When the archive is uploaded below a directory
			require.NoError(t, putBytes(backend, "vs/"+name, content))

			// Then its members are extracted next to it
			extracted := filepath.Join(bucketDir(dataDir), "vs", "lib", "inner")
			body, err := os.ReadFile(filepath.Join(extracted, "a.txt"))
			require.NoError(t, err)
			assert.Equal(t, "a", string(body))
			if runtime.GOOS != "windows" {
				info, err := os.Stat(filepath.Join(extracted, "run.sh"))
				require.NoError(t, err)
				assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
				info, err = os.Stat(filepath.Join(extracted, "a.txt"))
				require.NoError(t, err)
				assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
			}

			// And the listing shows the archive and each extracted file
			paths, err := backend.List(context.Background())
			require.NoError(t, err)
			assert.Equal(t, []string{
				"vs/" + name,
				"vs/lib/inner/a.txt",
				"vs/lib/inner/run.sh",
			}, paths)
		})
	}
}

func TestLocalBackendReplacesExtractedMembersOnReupload(t *testing.T) {
	t.Parallel()

	// Given an uploaded archive
	backend, dataDir := newTestLocalBackend(t, DefaultBucketID())
	require.NoError(t, putBytes(backend, "lib.tar.gz", tarGz(t, []member{
		{name: "inner/a.txt", body: "a"},
	})))

	// When the archive is uploaded again with different members
	require.NoError(t, putBytes(backend, "lib.tar.gz", tarGz(t, []member{
		{name: "inner/b.txt", body: "b"},
	})))

	// Then only the new members remain
	extracted := filepath.Join(bucketDir(dataDir), "lib", "inner")
	assert.NoFileExists(t, filepath.Join(extracted, "a.txt"))
	assert.FileExists(t, filepath.Join(extracted, "b.txt"))
	entries, err := os.ReadDir(bucketDir(dataDir))
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	assert.ElementsMatch(t, []string{"lib", "lib.tar.gz"}, names)
}

func TestLocalBackendDeleteRemovesExtractedMembers(t *testing.T) {
	t.Parallel()

	// Given an uploaded archive
	backend, dataDir := newTestLocalBackend(t, DefaultBucketID())
	require.NoError(t, putBytes(backend, "lib.zip", zipArchive(t, []member{
		{name: "inner/a.txt", body: "a"},
	})))

	// When the archive is deleted
	require.NoError(t, backend.Delete(context.Background(), "lib.zip"))

	// Then its extracted members are gone
	assert.NoDirExists(t, filepath.Join(bucketDir(dataDir), "lib"))
}

func TestLocalBackendDeleteLeavesUntrackedExtractionInPlace(t *testing.T) {
	t.Parallel()

	// Given an archive and directory from before the launcher tracked extraction ownership
	backend, dataDir := newTestLocalBackend(t, DefaultBucketID())
	directory := filepath.Join(bucketDir(dataDir), "lib")
	require.NoError(t, os.MkdirAll(directory, 0o700))
	archive := filepath.Join(bucketDir(dataDir), "lib.zip")
	member := filepath.Join(directory, "a.txt")
	require.NoError(t, os.WriteFile(archive, []byte("archive"), 0o600))
	require.NoError(t, os.WriteFile(member, []byte("keep"), 0o600))

	// When the archive is removed
	require.NoError(t, backend.Delete(context.Background(), "lib.zip"))

	// Then the launcher preserves files whose ownership it cannot establish
	assert.NoFileExists(t, archive)
	content, err := os.ReadFile(member)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(content))
}

func TestLocalBackendRejectsUnsafeArchives(t *testing.T) {
	t.Parallel()

	archives := map[string][]byte{
		"parent.tar.gz":   tarGz(t, []member{{name: "../escape.txt", body: "x"}}),
		"nested.tar.gz":   tarGz(t, []member{{name: "a/../../escape.txt", body: "x"}}),
		"absolute.tar.gz": tarGz(t, []member{{name: "/etc/escape.txt", body: "x"}}),
		"symlink.tar.gz": tarGz(t, []member{
			{name: "link", typeflag: tar.TypeSymlink, link: "/etc/passwd"},
		}),
		"hardlink.tar.gz": tarGz(t, []member{
			{name: "link", typeflag: tar.TypeLink, link: "a.txt"},
		}),
		"device.tar.gz": tarGz(t, []member{{name: "dev", typeflag: tar.TypeChar}}),
		"parent.zip":    zipArchive(t, []member{{name: "../escape.txt", body: "x"}}),
		"symlink.zip": zipArchive(t, []member{
			{name: "link", body: "/etc/passwd", mode: os.ModeSymlink | 0o777},
		}),
		"parent-component.tar.gz": tarGz(t, []member{{name: "inner/../a.txt", body: "a"}}),
		"parent-component.zip":    zipArchive(t, []member{{name: "inner/../a.txt", body: "a"}}),
		"corrupt.zip":             []byte("not a zip archive"),
	}
	for name, content := range archives {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			backend, dataDir := newTestLocalBackend(t, DefaultBucketID())

			// When
			err := putBytes(backend, name, content)

			// Then the upload fails and the bucket stays empty
			require.Error(t, err)
			assert.Contains(t, err.Error(), name)
			entries, readErr := os.ReadDir(bucketDir(dataDir))
			require.NoError(t, readErr)
			assert.Empty(t, entries)
			assert.NoFileExists(t, filepath.Join(dataDir, "bucketfs", "escape.txt"))
		})
	}
}

func TestLocalBackendRefusesToExtractOverAFile(t *testing.T) {
	t.Parallel()

	// Given a file named like the archive's extraction directory
	backend, _ := newTestLocalBackend(t, DefaultBucketID())
	put(t, backend, "lib", "plain file")

	// When
	err := putBytes(backend, "lib.zip", zipArchive(t, []member{{name: "a.txt", body: "a"}}))

	// Then
	require.Error(t, err)
	paths, listErr := backend.List(context.Background())
	require.NoError(t, listErr)
	assert.Equal(t, []string{"lib"}, paths)
}

func TestUpdateArchiveRestoresBothEntriesIfPublishingFails(t *testing.T) {
	t.Parallel()

	// Given an existing archive and extraction, with the replacement extraction missing
	parent := t.TempDir()
	archive := filepath.Join(parent, "lib.zip")
	directory := filepath.Join(parent, "lib")
	replacement := filepath.Join(parent, "staged.zip")
	require.NoError(t, os.WriteFile(archive, []byte("old archive"), 0o600))
	require.NoError(t, os.Mkdir(directory, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "old.txt"), []byte("old"), 0o600))
	require.NoError(t, os.WriteFile(replacement, []byte("new archive"), 0o600))

	root, err := os.OpenRoot(parent)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })

	// When publishing the second entry fails
	err = updateArchive(
		root,
		archiveEntry{target: "lib.zip", staged: "staged.zip", exists: true},
		archiveEntry{target: "lib", staged: "missing", exists: true},
	)

	// Then the original archive and extraction are restored
	require.Error(t, err)
	content, err := os.ReadFile(archive)
	require.NoError(t, err)
	assert.Equal(t, "old archive", string(content))
	content, err = os.ReadFile(filepath.Join(directory, "old.txt"))
	require.NoError(t, err)
	assert.Equal(t, "old", string(content))
}
