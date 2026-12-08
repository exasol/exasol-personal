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

	"github.com/exasol/exasol-personal/internal/launcherpaths"
)

const (
	runtimeDirPerm = 0o700
	tmpfsName      = "tmpfs"
	pathHashLength = 32
)

// filesystem describes the file system of a path. Local is true only for file
// systems known to keep file locks local to the machine and identities stable.
type filesystem struct {
	name  string
	local bool
}

// system holds everything that depends on the operating system, so tests can
// replace it.
type system struct {
	goos         string
	uid          int
	pid          int
	runtimeBase  string
	locksRoot    func() (string, error)
	filesystemOf func(path string) (filesystem, error)
	identity     func(path string) (string, error)
	fileOwner    func(info fs.FileInfo) (int, bool)
	openLockFile func(path string) (*os.File, error)
	tryLock      func(file *os.File, exclusive bool) error
	processStart func(pid int) (processStart, error)
	isTransient  func(err error) bool
	// beforeLock runs between opening and locking a lock file.
	beforeLock func(lockPath string)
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

// selectFolder picks the locks folder from the file system of the durable
// root, so that every launcher of a user on one machine picks the same one.
func (s *system) selectFolder() (locksFolder, error) {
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
		"%s is on a file system without reliable file locks (%s)", root, rootFS.name,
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

// checkRuntimeDir accepts only a private tmpfs directory of the user, which
// the system creates per login session and no other user can prepare.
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
	if info.Mode().Perm() != runtimeDirPerm {
		return fmt.Errorf(
			"the runtime directory %s has mode %04o instead of %04o",
			dir, info.Mode().Perm(), runtimeDirPerm,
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
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = pathErr.Err
	}

	return fmt.Errorf("the runtime directory %s cannot be checked: %w", dir, err)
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
	if s.goos == "windows" {
		normalized = strings.ToLower(dir)
	}
	sum := sha256.Sum256([]byte(normalized))

	return "path-" + hex.EncodeToString(sum[:])[:pathHashLength]
}
