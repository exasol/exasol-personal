// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build !windows

package bucketfs

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

//nolint:paralleltest // The umask is process-wide.
func TestDownloadFileRespectsTheUmask(t *testing.T) {
	// Given
	backend, _ := newTestLocalBackend(t, DefaultBucketID())
	work := t.TempDir()
	source := filepath.Join(work, "source.bin")
	require.NoError(t, os.WriteFile(source, []byte("payload"), 0o600))
	require.NoError(t, UploadFile(context.Background(), backend, source, "x.bin"))
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })

	// When
	target, err := DownloadFile(context.Background(), backend, "x.bin", work)

	// Then
	require.NoError(t, err)
	info, err := os.Stat(target)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}
