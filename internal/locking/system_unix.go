// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build unix

package locking

import (
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"syscall"
)

func osSystem() *system {
	return &system{
		locksDirSetting: os.Getenv(LocksDirEnvVar),
		goos:            runtime.GOOS,
		uid:             os.Getuid(),
		pid:             os.Getpid(),
		runtimeBase:     "/run/user",
		platform:        osPlatform{},
	}
}

func (osPlatform) filesystemOf(path string) (filesystem, error) {
	return filesystemOf(path)
}

func (osPlatform) identity(path string) (string, error) {
	return directoryIdentity(path)
}

func (osPlatform) fileOwner(info fs.FileInfo) (int, bool) {
	return fileOwner(info)
}

func (osPlatform) openLockFile(path string) (*os.File, error) {
	return openLockFile(path)
}

func (osPlatform) processStart(pid int) (processStart, error) {
	return processStartOf(pid)
}

func (osPlatform) isTransient(error) bool {
	return false
}

// directoryIdentity identifies path by device and inode, which survive a
// rename within the file system.
func directoryIdentity(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("identify %s: unsupported file information", path)
	}

	return fmt.Sprintf("%x-%x", stat.Dev, stat.Ino), nil
}

func fileOwner(info fs.FileInfo) (int, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}

	return int(stat.Uid), true
}

func openLockFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE, filePerm)
}
