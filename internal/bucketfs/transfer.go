// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// UploadFile streams the local file at source to path in the bucket.
func UploadFile(ctx context.Context, backend Backend, source, path string) error {
	file, err := os.Open(source)
	if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) {
		return fmt.Errorf("cannot read local file %s: %w", source, pathErr.Err)
	}
	if err != nil {
		return err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("cannot read local file %s: %w", source, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("cannot upload %s: not a regular file", source)
	}

	return backend.Put(ctx, path, file, info.Size())
}

// DownloadFile writes the file at path in the bucket to target. When target is an
// existing directory, the file keeps its base name inside it. An existing file is
// replaced only after the download completes.
func DownloadFile(ctx context.Context, backend Backend, path, target string) (string, error) {
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		target = filepath.Join(target, filepath.Base(filepath.FromSlash(path)))
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	tempPath := filepath.Join(filepath.Dir(target), tempFilePrefix+rand.Text())
	//nolint:gosec // The umask narrows the mode.
	temp, err := os.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, localFileMode)
	if err != nil {
		return "", fmt.Errorf("cannot write to %s: %w", filepath.Dir(target), err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = temp.Close()
			_ = os.Remove(tempPath)
		}
	}()

	if err := backend.Get(ctx, path, temp); err != nil {
		return "", err
	}
	if err := temp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tempPath, target); err != nil {
		return "", fmt.Errorf("cannot replace %s: %w", target, err)
	}
	committed = true

	return target, nil
}
