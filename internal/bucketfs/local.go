// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"context"
	"crypto/rand"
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
	tempFileMode   = 0o600
	tempDirMode    = 0o700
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
		dir:     filepath.Join("bucketfs", bucket.Service, bucket.Name),
		confirm: confirm,
	}
}

func (backend *LocalBackend) List(_ context.Context) ([]string, error) {
	paths := []string{}
	root, err := backend.openBucket(false)
	if errors.Is(err, fs.ErrNotExist) {
		return paths, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()

	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if strings.HasPrefix(name, tempFilePrefix) || name == archiveOwnershipDir {
			if entry.IsDir() {
				return fs.SkipDir
			}

			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}

		paths = append(paths, path)

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list %s: %w", root.Name(), err)
	}
	slices.Sort(paths)

	return paths, nil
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
	if err := validateLocalBucketPath(path); err != nil {
		return err
	}
	root, err := backend.openBucket(true)
	if err != nil {
		return err
	}
	defer root.Close()

	target := filepath.FromSlash(path)
	info, err := root.Lstat(target)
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
		extractTo, oldExtraction, err = backend.checkExtractionDirectory(root, dir)
		if err != nil {
			return err
		}
	}
	if err := ensureBucketPath(root, filepath.Dir(target)); err != nil {
		return err
	}

	tempPath, err := writeTempFile(ctx, root, filepath.Dir(target), content)
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", path, err)
	}
	defer root.Remove(tempPath)

	if extractTo == "" {
		return root.Rename(tempPath, target)
	}

	_, format, _ := archiveBaseName(filepath.Base(target))
	staging, err := extractArchive(ctx, root, tempPath, format, filepath.Dir(target))
	if err != nil {
		return fmt.Errorf("cannot extract %s: %w", path, err)
	}
	defer root.RemoveAll(staging)
	if err := recordArchiveOwnership(root, tempPath, staging); err != nil {
		return fmt.Errorf("cannot track extracted files for %s: %w", path, err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	return updateArchive(
		root,
		archiveEntry{target: target, staged: tempPath, exists: info != nil},
		archiveEntry{target: extractTo, staged: staging, exists: oldExtraction},
	)
}

func (backend *LocalBackend) Get(_ context.Context, path string, dest io.Writer) error {
	if err := validateLocalBucketPath(path); err != nil {
		return err
	}
	root, err := backend.openBucket(false)
	if err != nil {
		return notFoundOr(path, err)
	}
	defer root.Close()

	file, err := root.Open(filepath.FromSlash(path))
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
	if err := validateLocalBucketPath(path); err != nil {
		return err
	}
	root, err := backend.openBucket(false)
	if err != nil {
		return notFoundOr(path, err)
	}
	defer root.Close()

	target := filepath.FromSlash(path)
	info, err := root.Lstat(target)
	if err != nil {
		return notFoundOr(path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s", ErrNotFound, path)
	}
	if dir, ok := extractionDir(path); ok && info.Mode().IsRegular() {
		return removeArchive(root, target, info, filepath.FromSlash(dir))
	}

	return root.Remove(target)
}

func (backend *LocalBackend) checkExtractionDirectory(
	root *os.Root, path string,
) (string, bool, error) {
	if _, err := CleanPath(path); err != nil {
		return "", false, err
	}
	if err := validateLocalBucketPath(path); err != nil {
		return "", false, err
	}
	if IsSystemPath(path) {
		return "", false, fmt.Errorf("cannot change %s: %w", path, ErrSystemPath)
	}

	target := filepath.FromSlash(path)
	info, err := root.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return target, false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.IsDir() {
		return "", false, fmt.Errorf(
			"cannot use archive directory %s: a file with that name exists", path,
		)
	}
	if backend.confirm == nil {
		return "", false, fmt.Errorf("changing archive directory %s requires approval", path)
	}

	return target, true, backend.confirm(path)
}

func validateLocalBucketPath(path string) error {
	for segment := range strings.SplitSeq(path, "/") {
		if strings.EqualFold(segment, archiveOwnershipDir) {
			return fmt.Errorf("%w: %q is reserved for local archive tracking", ErrInvalidPath, path)
		}
	}

	return nil
}

// Open the bucket through the deployment data root so links in its ancestors
// cannot redirect the operation into another bucket.
func (backend *LocalBackend) openBucket(create bool) (*os.Root, error) {
	root, err := os.OpenRoot(backend.dataDir)
	if err != nil {
		return nil, err
	}

	for component := range strings.SplitSeq(backend.dir, string(filepath.Separator)) {
		next, err := openBucketDir(root, component, create)
		_ = root.Close()
		if err != nil {
			return nil, err
		}
		root = next
	}

	return root, nil
}

func openBucketDir(root *os.Root, name string, create bool) (*os.Root, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) && create {
		if err := mkdirForUDF(root, name); err != nil {
			return nil, err
		}
		info, err = root.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("bucket component %q is not a directory", name)
	}

	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = dir.Close()

		return nil, fmt.Errorf("bucket component %q changed while opening", name)
	}

	return dir, nil
}

func ensureBucketPath(root *os.Root, dir string) error {
	if dir == "." {
		return nil
	}

	current := ""
	for component := range strings.SplitSeq(dir, string(filepath.Separator)) {
		current = filepath.Join(current, component)
		if err := mkdirForUDF(root, current); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}

	return nil
}

func mkdirForUDF(root *os.Root, name string) error {
	if err := root.Mkdir(name, localDirMode); err != nil {
		return err
	}

	return makeUDFDirectoryTraversable(root, name)
}

func makeUDFDirectoryTraversable(root *os.Root, name string) error {
	dir, err := root.Open(name)
	if err != nil {
		return err
	}
	defer dir.Close()

	return dir.Chmod(localDirMode)
}

func temporaryBucketDir(root *os.Root, parent string) (string, error) {
	name := filepath.Join(parent, tempFilePrefix+rand.Text())
	if err := root.Mkdir(name, tempDirMode); err != nil {
		return "", err
	}

	return name, nil
}

// Stage the file beside its destination while keeping the open and rename
// anchored to the bucket.
func writeTempFile(
	ctx context.Context, root *os.Root, dir string, content io.Reader,
) (string, error) {
	name := filepath.Join(dir, tempFilePrefix+rand.Text())
	temp, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, tempFileMode)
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
		_ = root.Remove(name)

		return "", err
	}

	return name, nil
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
