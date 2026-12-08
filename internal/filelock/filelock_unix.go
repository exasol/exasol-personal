// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build unix

package filelock

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func lockHandle(handle uintptr, exclusive bool) error {
	how := unix.LOCK_SH
	if exclusive {
		how = unix.LOCK_EX
	}

	return flock(handle, how|unix.LOCK_NB)
}

func unlockHandle(handle uintptr) error {
	return flock(handle, unix.LOCK_UN)
}

func flock(handle uintptr, how int) error {
	for {
		err := unix.Flock(int(handle), how) //nolint:gosec // File descriptors fit in int.
		if !errors.Is(err, unix.EINTR) {
			return flockError(err)
		}
	}
}

func flockError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EWOULDBLOCK):
		return ErrWouldBlock
	case errors.Is(err, unix.ENOLCK), errors.Is(err, unix.EOPNOTSUPP), errors.Is(err, unix.ENOTSUP):
		return fmt.Errorf("%w: %w", ErrUnsupported, os.NewSyscallError("flock", err))
	default:
		return os.NewSyscallError("flock", err)
	}
}
