// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/exasol/exasol-personal/internal/filelock"
	"github.com/exasol/exasol-personal/internal/launcherpaths"
)

const (
	// LocksDirEnvVar names the environment variable that sets the locks
	// folder instead of the one the launcher selects.
	LocksDirEnvVar = "EXASOL_LAUNCHER_LOCKS_DIR"

	// othersWritePerm are the mode bits that let other users create files in
	// a folder, and so prepare or remove lock files.
	othersWritePerm = 0o022
	tmpfsName       = "tmpfs"
	windowsGOOS     = "windows"
	pathHashLength  = 32
)

// filesystem describes the file system of a path. Local is true only for file
// systems known to keep file locks local to the machine and identities stable.
type filesystem struct {
	name  string
	local bool
}

// platform holds the operating system calls of the locker. Tests replace
// single calls by embedding the operating system's platform.
type platform interface {
	locksRoot() (string, error)
	filesystemOf(path string) (filesystem, error)
	identity(path string) (string, error)
	fileOwner(info fs.FileInfo) (int, bool)
	openLockFile(path string) (*os.File, error)
	tryLock(file *os.File, exclusive bool) error
	processStart(pid int) (processStart, error)
	isTransient(err error) bool
	// beforeLock runs between opening and locking a lock file.
	beforeLock(lockPath string)
}

// system holds everything that depends on the operating system, so tests can
// replace it.
type system struct {
	platform

	// locksDirSetting is the value of LocksDirEnvVar, or empty if unset.
	locksDirSetting string
	goos            string
	uid             int
	pid             int
	runtimeBase     string
}

// osPlatform is the platform of the operating system the launcher runs on.
type osPlatform struct{}

func (osPlatform) locksRoot() (string, error) {
	return launcherpaths.LocksRootPath()
}

func (osPlatform) tryLock(file *os.File, exclusive bool) error {
	return filelock.TryLock(file, exclusive)
}

func (osPlatform) beforeLock(string) {
	// Only tests act between opening and locking a lock file.
}

type locksFolder struct {
	path string
	// sticky marks files that periodic clean-up of the runtime directory
	// must keep.
	sticky bool
}

type noLocalFolderError struct {
	reason string
}

func (e *noLocalFolderError) Error() string {
	return e.reason
}

// selectFolder picks the folder that LocksDirEnvVar sets or, without it, the
// locks folder from the file system of the launcher folder, so that every
// launcher of a user on one machine picks the same one.
func (s *system) selectFolder() (locksFolder, error) {
	if s.locksDirSetting != "" {
		return s.checkLocksDirSetting(s.locksDirSetting)
	}
	root, err := s.locksRoot()
	if err != nil {
		return locksFolder{}, err
	}
	rootFS, err := s.nearestFilesystem(root)
	if err != nil {
		return locksFolder{}, err
	}
	if rootFS.local {
		return locksFolder{path: root}, nil
	}

	reason := fmt.Sprintf(
		"%s is on a %s file system without reliable file locks", root, rootFS.name,
	)
	if s.goos != "linux" {
		return locksFolder{}, &noLocalFolderError{reason: reason}
	}
	runtimeDir := filepath.Join(s.runtimeBase, strconv.Itoa(s.uid))
	if err := s.checkRuntimeDir(runtimeDir); err != nil {
		return locksFolder{}, &noLocalFolderError{reason: reason + ", and " + err.Error()}
	}

	return locksFolder{path: launcherpaths.RuntimeLocksRootPath(runtimeDir), sticky: true}, nil
}

// checkLocksDirSetting accepts the folder that the user set for lock files
// only if it exists, as a missing one may be a typo, and if it is on a known
// local file system that other users cannot write to. Windows rejects the
// setting: its launcher folder is always local, and folder access there is
// not checked.
func (s *system) checkLocksDirSetting(dir string) (locksFolder, error) {
	settingError := func(reason string) (locksFolder, error) {
		return locksFolder{}, &LocksDirError{Path: dir, Reason: reason}
	}
	if s.goos == windowsGOOS {
		return locksFolder{}, &LocksDirError{Path: dir, Unsupported: true}
	}
	if !filepath.IsAbs(dir) {
		return settingError("is not an absolute path")
	}
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return settingError("does not exist")
	}
	if err != nil {
		return settingError("cannot be checked: " + unwrapPathError(err).Error())
	}
	if !info.IsDir() {
		return settingError("is not a folder")
	}
	if owner, ok := s.fileOwner(info); ok && owner != s.uid {
		return settingError(fmt.Sprintf("is not owned by user %d", s.uid))
	}
	if info.Mode().Perm()&othersWritePerm != 0 {
		return settingError(fmt.Sprintf(
			"is writable by other users (mode %04o)", info.Mode().Perm(),
		))
	}
	dirFS, err := s.filesystemOf(dir)
	if err != nil {
		return settingError("cannot be checked: " + unwrapPathError(err).Error())
	}
	if !dirFS.local {
		return settingError(fmt.Sprintf(
			"is on a %s file system without reliable file locks", dirFS.name,
		))
	}

	return locksFolder{path: dir}, nil
}

// nearestFilesystem reports the file system of path or, while it does not
// exist yet, of its nearest existing parent.
func (s *system) nearestFilesystem(path string) (filesystem, error) {
	for {
		result, err := s.filesystemOf(path)
		parent := filepath.Dir(path)
		if !errors.Is(err, fs.ErrNotExist) || parent == path {
			return result, err
		}
		path = parent
	}
}

// checkRuntimeDir accepts only a tmpfs directory of the user that other users
// cannot write to, which the system creates per login session and no other
// user can prepare. WSL creates it with mode 0755.
func (s *system) checkRuntimeDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return runtimeDirError(dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("the runtime directory %s is not a directory", dir)
	}
	if owner, ok := s.fileOwner(info); !ok || owner != s.uid {
		return fmt.Errorf("the runtime directory %s is not owned by user %d", dir, s.uid)
	}
	if info.Mode().Perm()&othersWritePerm != 0 {
		return fmt.Errorf(
			"the runtime directory %s is writable by other users (mode %04o)",
			dir, info.Mode().Perm(),
		)
	}
	dirFS, err := s.filesystemOf(dir)
	if err != nil {
		return runtimeDirError(dir, err)
	}
	if dirFS.name != tmpfsName {
		return fmt.Errorf("the runtime directory %s is not on tmpfs (%s)", dir, dirFS.name)
	}

	return nil
}

// runtimeDirError describes why the runtime directory could not be checked
// without the name of the failed system call.
func runtimeDirError(dir string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the runtime directory %s does not exist", dir)
	}

	return fmt.Errorf(
		"the runtime directory %s cannot be checked: %w", dir, unwrapPathError(err),
	)
}

// unwrapPathError drops the system call and path from err, which the
// message that reports it names itself.
func unwrapPathError(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return pathErr.Err
	}

	return err
}

// lockName is the base name of a lock file, and the identity of the locked
// directory that it is named after, which is empty for path names.
type lockName struct {
	name     string
	identity string
}

// lockName names the lock file of dir after its identity on a known local
// file system, which survives a rename, and after its path elsewhere, where
// identities may change.
func (s *system) lockName(dir string) (lockName, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return lockName{}, err
	}
	if !info.IsDir() {
		return lockName{}, fmt.Errorf("lock %s: not a directory", dir)
	}

	dirFS, err := s.filesystemOf(dir)
	if err != nil {
		return lockName{}, err
	}
	if !dirFS.local {
		return lockName{name: s.pathLockName(dir)}, nil
	}

	identity, err := s.identity(dir)
	if err != nil {
		return lockName{}, err
	}

	return lockName{name: "id-" + identity, identity: identity}, nil
}

func (s *system) pathLockName(dir string) string {
	normalized := dir
	if s.goos == windowsGOOS {
		normalized = strings.ToLower(dir)
	}
	sum := sha256.Sum256([]byte(normalized))

	return "path-" + hex.EncodeToString(sum[:])[:pathHashLength]
}
