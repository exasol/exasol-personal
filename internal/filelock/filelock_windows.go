// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build windows

package filelock

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// Windows locks are mandatory byte ranges, so the lock covers the largest
// range and lock files carry no content to read or write.
const allBytes = ^uint32(0)

func lockHandle(handle uintptr, exclusive bool) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}

	err := windows.LockFileEx(
		windows.Handle(handle), flags, 0, allBytes, allBytes, new(windows.Overlapped),
	)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return ErrWouldBlock
	case errors.Is(err, windows.ERROR_NOT_SUPPORTED):
		return fmt.Errorf("%w: %w", ErrUnsupported, os.NewSyscallError("LockFileEx", err))
	default:
		return os.NewSyscallError("LockFileEx", err)
	}
}

func unlockHandle(handle uintptr) error {
	err := windows.UnlockFileEx(
		windows.Handle(handle), 0, allBytes, allBytes, new(windows.Overlapped),
	)
	if err != nil {
		return os.NewSyscallError("UnlockFileEx", err)
	}

	return nil
}
