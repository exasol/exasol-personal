// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"errors"
	"fmt"
	"io/fs"
	"time"

	"golang.org/x/sys/unix"
)

func filesystemOf(path string) (filesystem, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return filesystem{}, &fs.PathError{Op: "statfs", Path: path, Err: err}
	}
	name := unix.ByteSliceToString(stat.Fstypename[:])

	return filesystem{name: name, local: name == "apfs" || name == "hfs"}, nil
}

func processStartOf(pid int) (processStart, error) {
	if err := unix.Kill(pid, 0); errors.Is(err, unix.ESRCH) {
		return processStart{}, errProcessNotRunning
	}
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return processStart{}, err
	}
	started := info.Proc.P_starttime

	return processStart{
		id:   fmt.Sprintf("%d.%06d", started.Sec, started.Usec),
		time: time.Unix(started.Sec, int64(started.Usec)*int64(time.Microsecond)),
	}, nil
}
