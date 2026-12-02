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

// LocalBackend stores a bucket in a directory of a local deployment's data directory.
type LocalBackend struct {
	dataDir string
	dir     string
}

var _ Backend = (*LocalBackend)(nil)

// NewLocalBackend returns the backend for bucket below a local deployment's data
// directory, where the database finds it as /buckets/<service>/<bucket>.
func NewLocalBackend(dataDir string, bucket Bucket) *LocalBackend {
	return &LocalBackend{
		dataDir: dataDir,
		dir:     filepath.Join(dataDir, "bucketfs", bucket.Service, bucket.Name),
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
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), tempFilePrefix) {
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

	return paths, nil
}

func (backend *LocalBackend) Put(
	ctx context.Context,
	path string,
	content io.Reader,
	_ int64,
) error {
	target := backend.filePath(path)
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		return fmt.Errorf("cannot replace directory %s with a file", path)
	}
	if err := backend.ensureDir(filepath.Dir(target)); err != nil {
		return err
	}

	return writeFileAtomically(ctx, target, content)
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

	return os.Remove(target)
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
		err := os.Mkdir(current, localDirMode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to create bucket directory %s: %w", current, err)
		}
		if err := os.Chmod(current, localDirMode); err != nil {
			return err
		}
	}

	return nil
}

// writeFileAtomically streams content into a temporary file next to target and
// renames it into place, so readers never see a partial file.
func writeFileAtomically(ctx context.Context, target string, content io.Reader) error {
	temp, err := os.CreateTemp(filepath.Dir(target), tempFilePrefix+"*")
	if err != nil {
		return fmt.Errorf("failed to create a temporary file for %s: %w", target, err)
	}
	tempPath := temp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = temp.Close()
			_ = os.Remove(tempPath)
		}
	}()

	if _, err := copyContext(ctx, temp, content); err != nil {
		return fmt.Errorf("failed to write %s: %w", target, err)
	}
	if err := temp.Chmod(localFileMode); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, target); err != nil {
		return fmt.Errorf("failed to replace %s: %w", target, err)
	}
	committed = true

	return nil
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
