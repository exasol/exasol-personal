// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"time"

	"golang.org/x/sys/windows"
)

const stillActive = 259

func osSystem() *system {
	return &system{
		locksDirSetting: os.Getenv(LocksDirEnvVar),
		goos:            runtime.GOOS,
		uid:             os.Getuid(),
		pid:             os.Getpid(),
		platform:        osPlatform{},
	}
}

func (osPlatform) filesystemOf(path string) (filesystem, error) {
	return filesystemOf(path)
}

func (osPlatform) identity(path string) (string, error) {
	return directoryIdentity(path)
}

func (osPlatform) fileOwner(fs.FileInfo) (int, bool) {
	return 0, false
}

func (osPlatform) openLockFile(path string) (*os.File, error) {
	return openLockFile(path)
}

func (osPlatform) processStart(pid int) (processStart, error) {
	return processStartOf(pid)
}

func (osPlatform) isTransient(err error) bool {
	return isTransientFileError(err)
}

// Windows refuses to open, create, rename, or delete a file while another
// process briefly holds a conflicting handle, for example a concurrent
// launcher removing a lock file or a virus scanner opening a new one. Such
// failures clear once that handle closes.
func isTransientFileError(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// openLockFile shares delete access, so an exclusive holder can remove the
// lock file while other launchers have it open.
func openLockFile(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(
		name,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}

	return os.NewFile(uintptr(handle), path), nil
}

// directoryIdentity identifies path by volume serial number and file index,
// which survive a rename within the volume.
func directoryIdentity(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(
		name,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return "", &fs.PathError{Op: "open", Path: path, Err: err}
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return "", &fs.PathError{Op: "identify", Path: path, Err: err}
	}

	return fmt.Sprintf(
		"%08x-%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow,
	), nil
}

func filesystemOf(path string) (filesystem, error) {
	if _, err := os.Stat(path); err != nil {
		return filesystem{}, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return filesystem{}, err
	}
	var root [windows.MAX_PATH + 1]uint16
	if err := windows.GetVolumePathName(name, &root[0], uint32(len(root))); err != nil {
		return filesystem{}, &fs.PathError{Op: "GetVolumePathName", Path: path, Err: err}
	}
	if windows.GetDriveType(&root[0]) == windows.DRIVE_REMOTE {
		return filesystem{name: "network drive"}, nil
	}
	var fsName [windows.MAX_PATH + 1]uint16
	if err := windows.GetVolumeInformation(
		&root[0], nil, 0, nil, nil, nil, &fsName[0], uint32(len(fsName)),
	); err != nil {
		return filesystem{}, &fs.PathError{Op: "GetVolumeInformation", Path: path, Err: err}
	}
	fsType := windows.UTF16ToString(fsName[:])

	return filesystem{name: fsType, local: fsType == "NTFS" || fsType == "ReFS"}, nil
}

func processStartOf(pid int) (processStart, error) {
	//nolint:gosec // Windows process IDs fit in 32 bits.
	handle, err := windows.OpenProcess(
		windows.PROCESS_QUERY_LIMITED_INFORMATION,
		false,
		uint32(pid),
	)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return processStart{}, errProcessNotRunning
	} else if err != nil {
		return processStart{}, err
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	var exitCode uint32
	if err := windows.GetExitCodeProcess(handle, &exitCode); err != nil {
		return processStart{}, err
	}
	if exitCode != stillActive {
		return processStart{}, errProcessNotRunning
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return processStart{}, err
	}

	return processStart{
		id:   strconv.FormatInt(created.Nanoseconds(), 10),
		time: time.Unix(0, created.Nanoseconds()),
	}, nil
}
