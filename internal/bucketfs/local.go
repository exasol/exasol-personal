// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// The UDF sandbox runs as a different user than the launcher, so bucket
	// content must be readable and traversable by others.
	localDirMode  = 0o755
	localFileMode = 0o644

	tempFilePrefix = ".bucketfs-"
)

type ConfirmDirectoryChange func(path string) error

// LocalBackend stores a bucket in a directory of a local deployment's data directory.
type LocalBackend struct {
	dataDir string
	dir     string
	confirm ConfirmDirectoryChange
}

var _ Backend = (*LocalBackend)(nil)

// NewLocalBackend returns the backend for bucket below a local deployment's data
// directory, where the database finds it as /buckets/<service>/<bucket>.
func NewLocalBackend(dataDir string, bucket Bucket, confirm ConfirmDirectoryChange) *LocalBackend {
	return &LocalBackend{
		dataDir: dataDir,
		dir:     filepath.Join(dataDir, "bucketfs", bucket.Service, bucket.Name),
		confirm: confirm,
	}
}

func (backend *LocalBackend) List(_ context.Context) ([]string, error) {
	paths := []string{}
	err := filepath.WalkDir(backend.dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && path == backend.dir {
				return fs.SkipAll
			}

			return err
		}
		if strings.HasPrefix(entry.Name(), tempFilePrefix) {
			if entry.IsDir() {
				return fs.SkipDir
			}

			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}

		relative, err := filepath.Rel(backend.dir, path)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(relative))

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list %s: %w", backend.dir, err)
	}
	slices.Sort(paths)

	return withoutExtractedMembers(paths), nil
}

// withoutExtractedMembers hides the files extracted from archives, matching the
// cloud listing, which shows only the archives.
func withoutExtractedMembers(paths []string) []string {
	extracted := []string{}
	for _, path := range paths {
		if dir, ok := extractionDir(path); ok {
			extracted = append(extracted, dir)
		}
	}

	return slices.DeleteFunc(paths, func(path string) bool {
		return slices.ContainsFunc(extracted, func(dir string) bool {
			return strings.HasPrefix(path, dir+"/")
		})
	})
}

// extractionDir returns the bucket-relative directory an archive is extracted into.
func extractionDir(path string) (string, bool) {
	dir, name := pathpkg.Split(path)
	base, _, ok := archiveBaseName(name)

	return dir + base, ok
}

func (backend *LocalBackend) Put(
	ctx context.Context,
	path string,
	content io.Reader,
	_ int64,
) error {
	target := backend.filePath(path)
	info, err := os.Lstat(target)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if info != nil && info.IsDir() {
		return fmt.Errorf("cannot replace directory %s with a file", path)
	}

	dir, archive := extractionDir(path)
	var extractTo string
	var oldExtraction bool
	if archive {
		extractTo, oldExtraction, err = backend.checkExtractionDirectory(dir, true)
		if err != nil {
			return err
		}
	}
	if err := backend.ensureDir(filepath.Dir(target)); err != nil {
		return err
	}

	tempPath, err := writeTempFile(ctx, filepath.Dir(target), content)
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", path, err)
	}
	defer os.Remove(tempPath)

	if extractTo == "" {
		return os.Rename(tempPath, target)
	}

	_, format, _ := archiveBaseName(filepath.Base(target))
	staging, err := extractArchive(ctx, tempPath, format, filepath.Dir(target))
	if err != nil {
		return fmt.Errorf("cannot extract %s: %w", path, err)
	}
	defer os.RemoveAll(staging)

	if err := ctx.Err(); err != nil {
		return err
	}

	return updateArchive(
		archiveEntry{target: target, staged: tempPath, exists: info != nil},
		archiveEntry{target: extractTo, staged: staging, exists: oldExtraction},
	)
}

func (backend *LocalBackend) Get(_ context.Context, path string, dest io.Writer) error {
	file, err := os.Open(backend.filePath(path))
	if err != nil {
		return notFoundOr(path, err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s", ErrNotFound, path)
	}

	_, err = io.Copy(dest, file)

	return err
}

func (backend *LocalBackend) Delete(_ context.Context, path string) error {
	target := backend.filePath(path)
	info, err := os.Lstat(target)
	if err != nil {
		return notFoundOr(path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s", ErrNotFound, path)
	}
	if dir, ok := extractionDir(path); ok {
		extracted, exists, err := backend.checkExtractionDirectory(dir, false)
		if err != nil {
			return err
		}
		if exists {
			return updateArchive(
				archiveEntry{target: target, exists: true},
				archiveEntry{target: extracted, exists: true},
			)
		}
	}

	return os.Remove(target)
}

func (backend *LocalBackend) checkExtractionDirectory(
	path string, replacing bool,
) (string, bool, error) {
	if _, err := CleanPath(path); err != nil {
		return "", false, err
	}
	if IsSystemPath(path) {
		return "", false, fmt.Errorf("cannot change %s: %w", path, ErrSystemPath)
	}

	target := backend.filePath(path)
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return target, false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.IsDir() {
		if !replacing {
			return target, false, nil
		}

		return "", false, fmt.Errorf(
			"cannot use archive directory %s: a file with that name exists", path,
		)
	}
	if backend.confirm == nil {
		return "", false, fmt.Errorf("changing archive directory %s requires approval", path)
	}

	return target, true, backend.confirm(path)
}

func (backend *LocalBackend) filePath(path string) string {
	return filepath.Join(backend.dir, filepath.FromSlash(path))
}

// ensureDir creates the missing directories between the data directory and dir.
// Existing directories keep their permissions because the database may own them.
func (backend *LocalBackend) ensureDir(dir string) error {
	relative, err := filepath.Rel(backend.dataDir, dir)
	if err != nil {
		return err
	}

	current := backend.dataDir
	for component := range strings.SplitSeq(relative, string(filepath.Separator)) {
		current = filepath.Join(current, component)
		//nolint:gosec // The UDF user must traverse this directory.
		err := os.Mkdir(current, localDirMode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to create bucket directory %s: %w", current, err)
		}
		//nolint:gosec // The UDF user must traverse this directory despite the launcher umask.
		if err := os.Chmod(current, localDirMode); err != nil {
			return err
		}
	}

	return nil
}

// writeTempFile streams content into a new temporary file in dir, so the caller
// can rename it into place and readers never see a partial file.
func writeTempFile(ctx context.Context, dir string, content io.Reader) (string, error) {
	temp, err := os.CreateTemp(dir, tempFilePrefix+"*")
	if err != nil {
		return "", err
	}

	_, err = copyContext(ctx, temp, content)
	if err == nil {
		err = temp.Chmod(localFileMode)
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(temp.Name())

		return "", err
	}

	return temp.Name(), nil
}

func notFoundOr(path string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotFound, path)
	}

	return err
}

// copyContext copies like io.Copy but stops once ctx is done.
func copyContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	return io.Copy(dst, readerFunc(func(buffer []byte) (int, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}

		return src.Read(buffer)
	}))
}

type readerFunc func([]byte) (int, error)

func (read readerFunc) Read(buffer []byte) (int, error) {
	return read(buffer)
}
