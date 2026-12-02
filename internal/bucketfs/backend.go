// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"context"
	"errors"
	"io"
)

var ErrNotFound = errors.New("file not found in bucket")

// Backend accesses the files of one bucket by bucket-relative path.
type Backend interface {
	// List returns the bucket-relative paths of all files in the bucket, sorted.
	List(ctx context.Context) ([]string, error)
	// Put stores size bytes from content at path, replacing an existing file.
	Put(ctx context.Context, path string, content io.Reader, size int64) error
	// Get writes the content of the file at path to dest.
	Get(ctx context.Context, path string, dest io.Writer) error
	// Delete removes the file at path.
	Delete(ctx context.Context, path string) error
}
