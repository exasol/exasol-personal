// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	zfsSuperMagic  = 0x2fc12fc1
	ntfs3Magic     = 0x7366746e
	nfsSuperMagic  = 0x6969
	smb2Magic      = 0xfe534d42
	cifsMagic      = 0xff534d42
	fuseSuperMagic = 0x65735546
)

var linuxFilesystems = map[uint32]filesystem{
	unix.EXT4_SUPER_MAGIC:      {name: "ext4", local: true},
	unix.XFS_SUPER_MAGIC:       {name: "xfs", local: true},
	unix.BTRFS_SUPER_MAGIC:     {name: "btrfs", local: true},
	zfsSuperMagic:              {name: "zfs", local: true},
	unix.TMPFS_MAGIC:           {name: tmpfsName, local: true},
	unix.F2FS_SUPER_MAGIC:      {name: "f2fs", local: true},
	unix.MSDOS_SUPER_MAGIC:     {name: "vfat", local: true},
	unix.EXFAT_SUPER_MAGIC:     {name: "exfat", local: true},
	ntfs3Magic:                 {name: "ntfs3", local: true},
	unix.OVERLAYFS_SUPER_MAGIC: {name: "overlayfs", local: true},
	nfsSuperMagic:              {name: "nfs"},
	smb2Magic:                  {name: "smb2"},
	cifsMagic:                  {name: "cifs"},
	fuseSuperMagic:             {name: "fuse"},
}

func filesystemOf(path string) (filesystem, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return filesystem{}, &fs.PathError{Op: "statfs", Path: path, Err: err}
	}

	return linuxFilesystem(uint32(stat.Type)), nil //nolint:gosec // Magic numbers are 32 bits.
}

func linuxFilesystem(magic uint32) filesystem {
	if known, ok := linuxFilesystems[magic]; ok {
		return known
	}

	return filesystem{name: fmt.Sprintf("file system type 0x%x", magic)}
}

// Linux reports process start times in clock ticks since boot, and its
// user-space tick rate is fixed at 100 per second.
const clockTicksPerSecond = 100

const startTimeField = 19 // Field 22 of /proc/<pid>/stat, counted after the command name.

var bootTime = sync.OnceValues(func() (time.Time, error) {
	content, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, err
	}
	for line := range strings.Lines(string(content)) {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil {
				return time.Time{}, err
			}

			return time.Unix(seconds, 0), nil
		}
	}

	return time.Time{}, errors.New("boot time missing in /proc/stat")
})

func processStartOf(pid int) (processStart, error) {
	content, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if errors.Is(err, fs.ErrNotExist) {
		return processStart{}, errProcessNotRunning
	} else if err != nil {
		return processStart{}, err
	}

	end := bytes.LastIndexByte(content, ')')
	fields := strings.Fields(string(content[end+1:]))
	if end < 0 || len(fields) <= startTimeField {
		return processStart{}, fmt.Errorf("parse /proc/%d/stat", pid)
	}
	// A zombie has ended and released its locks.
	if fields[0] == "Z" || fields[0] == "X" {
		return processStart{}, errProcessNotRunning
	}
	ticks, err := strconv.ParseInt(fields[startTimeField], 10, 64)
	if err != nil {
		return processStart{}, fmt.Errorf("parse /proc/%d/stat: %w", pid, err)
	}

	start := processStart{id: fields[startTimeField]}
	if boot, err := bootTime(); err == nil {
		start.time = boot.Add(time.Duration(ticks) * time.Second / clockTicksPerSecond)
	}

	return start, nil
}
