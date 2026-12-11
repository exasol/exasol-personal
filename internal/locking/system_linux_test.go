// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestLinuxFilesystem_KnowsLocalFileSystems(t *testing.T) {
	t.Parallel()

	for magic, want := range map[uint32]filesystem{
		unix.EXT4_SUPER_MAGIC:      {name: "ext4", local: true},
		unix.XFS_SUPER_MAGIC:       {name: "xfs", local: true},
		unix.BTRFS_SUPER_MAGIC:     {name: "btrfs", local: true},
		0x2fc12fc1:                 {name: "zfs", local: true},
		unix.TMPFS_MAGIC:           {name: "tmpfs", local: true},
		unix.F2FS_SUPER_MAGIC:      {name: "f2fs", local: true},
		unix.MSDOS_SUPER_MAGIC:     {name: "vfat", local: true},
		unix.EXFAT_SUPER_MAGIC:     {name: "exfat", local: true},
		0x7366746e:                 {name: "ntfs3", local: true},
		unix.NFS_SUPER_MAGIC:       {name: "nfs"},
		0xff534d42:                 {name: "cifs"},
		unix.OVERLAYFS_SUPER_MAGIC: {name: "overlayfs", local: true},
		unix.V9FS_MAGIC:            {name: "file system type 0x1021997"},
	} {
		// When
		got := linuxFilesystem(magic)

		// Then
		require.Equal(t, want, got)
	}
}

func TestFilesystemOf_ReportsMissingPaths(t *testing.T) {
	t.Parallel()

	// When
	_, existingErr := filesystemOf(t.TempDir())
	_, missingErr := filesystemOf(filepath.Join(t.TempDir(), "missing"))

	// Then
	require.NoError(t, existingErr)
	require.ErrorIs(t, missingErr, os.ErrNotExist)
}

func TestProcessStartOf_IdentifiesRunningProcesses(t *testing.T) {
	t.Parallel()

	// Given
	ended := exec.CommandContext(t.Context(), "true")
	require.NoError(t, ended.Run())

	// When
	first, firstErr := processStartOf(os.Getpid())
	second, secondErr := processStartOf(os.Getpid())
	_, endedErr := processStartOf(ended.Process.Pid)

	// Then
	require.NoError(t, firstErr)
	require.NoError(t, secondErr)
	require.Equal(t, first, second)
	require.NotEmpty(t, first.id)
	require.WithinDuration(t, time.Now(), first.time, time.Hour)
	require.ErrorIs(t, endedErr, errProcessNotRunning)
}

func TestDirectoryIdentity_FollowsTheDirectoryNotThePath(t *testing.T) {
	t.Parallel()

	// Given
	dir := newDir(t)
	original, err := directoryIdentity(dir)
	require.NoError(t, err)

	// When
	require.NoError(t, os.Rename(dir, dir+"-renamed"))
	renamed, renamedErr := directoryIdentity(dir + "-renamed")
	require.NoError(t, os.Mkdir(dir, 0o700))
	replaced, replacedErr := directoryIdentity(dir)

	// Then
	require.NoError(t, renamedErr)
	require.NoError(t, replacedErr)
	require.Equal(t, original, renamed)
	require.NotEqual(t, original, replaced)
}
