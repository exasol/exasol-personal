// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/exasol/exasol-personal/internal/filelock"
)

const (
	defaultAcquireTimeout = 1 * time.Second
	releaseTimeout        = 5 * time.Second
	retryInterval         = 200 * time.Millisecond
	// A lock file or directory that changes while being locked was just
	// renamed, removed, or replaced, so a few attempts settle on its fate.
	changedAttempts = 3
	dirPerm         = 0o700
	filePerm        = 0o600
	defaultCommand  = "exasol"
)

var errChanged = errors.New("lock file or directory changed while locking")

// blockedError reports a lock that another process holds, through the lock
// file or through a marker of an older launcher version.
type blockedError struct {
	lockPath   string
	markerPath string
}

func (*blockedError) Error() string {
	return "lock is held by another process"
}

type directoryState int

const (
	directoryPresent directoryState = iota
	directoryMissing
	directoryReplaced
)

type heldLock struct {
	file       *os.File
	folder     locksFolder
	lockPath   string
	dir        string
	identity   string
	mode       Mode
	recordPath string
}

// NewOSLocker returns a locker that locks with operating system file locks.
func NewOSLocker() Locker {
	return lockerFor(osSystem())
}

type osLocker struct {
	sys      *system
	ownStart func() (processStart, error)

	mu      sync.Mutex
	command string
}

func lockerFor(sys *system) *osLocker {
	return &osLocker{
		sys:     sys,
		command: defaultCommand,
		ownStart: sync.OnceValues(
			func() (processStart, error) { return sys.processStart(sys.pid) },
		),
	}
}

func (l *osLocker) SetCommand(command string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.command = command
}

func (l *osLocker) Lock(
	ctx context.Context,
	dir string,
	mode Mode,
	opts ...Option,
) (*Handle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved, folder, err := l.prepare(dir)
	if err != nil {
		return nil, err
	}
	lockCtx, cancel := withTimeoutIfMissing(ctx, defaultAcquireTimeout)
	defer cancel()

	options := applyOptions(opts)
	var blocked *blockedError
	notified := false
	for {
		handle, err := l.tryAcquire(dir, resolved, folder, mode, options)
		if err == nil {
			return handle, nil
		}

		var transientErr error
		switch {
		case !errors.As(err, &blocked):
			if !l.sys.isTransient(err) {
				return nil, err
			}
			transientErr = err
		case options.noWait:
			return nil, l.waitError(dir, context.DeadlineExceeded, blocked, nil, options)
		case options.onWait != nil && !notified:
			notified = true
			options.onWait()
		default:
		}
		if waitErr := sleepWithContext(lockCtx, retryInterval); waitErr != nil {
			return nil, l.waitError(dir, waitErr, blocked, transientErr, options)
		}
	}
}

func (l *osLocker) ClearOlderVersionLocks(dir string) (bool, error) {
	resolved, folder, err := l.prepare(dir)
	if err != nil {
		return false, err
	}
	held, err := l.tryLockWithoutWaiting(dir, resolved, folder)
	if blocked, ok := errors.AsType[*blockedError](err); ok {
		return false, l.inUseError(dir, blocked)
	} else if err != nil {
		return false, err
	}

	removed, err := removeMarkers(resolved)

	return removed, errors.Join(err, l.release(held))
}

func (l *osLocker) Inspect(dir string) (State, error) {
	resolved, folder, err := l.prepare(dir)
	if err != nil {
		return State{}, err
	}
	var state State
	held, err := l.tryLockWithoutWaiting(dir, resolved, folder)
	if blocked, ok := errors.AsType[*blockedError](err); ok {
		state.InUse = true
		state.Holders = l.inUseError(dir, blocked).Holders
	} else if err != nil {
		return State{}, err
	} else if err := l.release(held); err != nil {
		return State{}, err
	}

	markers, err := markerPaths(resolved)
	if err != nil {
		return State{}, missingDirectory(dir, err)
	}
	if len(markers) > 0 {
		state.MarkerPath = markers[0]
	}

	return state, nil
}

// tryLockWithoutWaiting takes the exclusive lock without waiting for another
// holder, retrying only transient file errors as Lock does.
func (l *osLocker) tryLockWithoutWaiting(
	dir, resolved string, folder locksFolder,
) (*heldLock, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultAcquireTimeout)
	defer cancel()
	for {
		held, err := l.tryLock(dir, resolved, folder, Exclusive, false)
		if err == nil || !l.sys.isTransient(err) {
			return held, err
		}
		if sleepWithContext(ctx, retryInterval) != nil {
			return nil, err
		}
	}
}

func (l *osLocker) tryAcquire(
	dir, resolved string, folder locksFolder, mode Mode, opts options,
) (*Handle, error) {
	held, err := l.tryLock(dir, resolved, folder, mode, true)
	if err != nil {
		return nil, err
	}
	locks := []*heldLock{held}
	if opts.destination != "" && held.identity == "" {
		destination, err := l.tryLockDestination(opts.destination, folder, mode)
		if err != nil {
			return nil, errors.Join(err, l.releaseAll(locks))
		}
		locks = append(locks, destination)
	}
	for _, lock := range locks {
		if err := l.record(lock); err != nil {
			return nil, errors.Join(err, l.releaseAll(locks))
		}
	}

	return &Handle{release: func() error { return l.releaseAll(locks) }}, nil
}

// tryLockDestination locks the path lock file of a directory that a holder
// is about to rename to destination, so the rename does not end the lock.
func (l *osLocker) tryLockDestination(
	destination string, folder locksFolder, mode Mode,
) (*heldLock, error) {
	resolved, err := resolveExistingPrefix(destination)
	if err != nil {
		return nil, err
	}
	name := l.sys.pathLockName(resolved)
	for range changedAttempts {
		file, lockPath, err := l.openAndLock(destination, folder, name, mode)
		if err != nil {
			return nil, err
		}
		held := &heldLock{
			file: file, folder: folder, lockPath: lockPath, dir: resolved, mode: mode,
		}
		current, err := l.ownsLockFile(held)
		if err == nil && current {
			return held, nil
		}
		err = errors.Join(err, filelock.Unlock(file), file.Close())
		if err != nil {
			return nil, err
		}
	}

	return nil, &blockedError{}
}

func (l *osLocker) currentCommand() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.command
}

func (l *osLocker) prepare(dir string) (string, locksFolder, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", locksFolder{}, err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", locksFolder{}, missingDirectory(dir, err)
	}
	folder, err := l.sys.selectFolder()
	if _, ok := errors.AsType[*noLocalFolderError](err); ok {
		return "", locksFolder{}, l.noLockSupportError(dir, err)
	} else if err != nil {
		return "", locksFolder{}, err
	}

	return resolved, folder, nil
}

func (l *osLocker) noLockSupportError(dir string, err error) *NoLockSupportError {
	return &NoLockSupportError{
		Path: dir, Err: err, LocksDirUnsupported: l.sys.goos == windowsGOOS,
	}
}

func (l *osLocker) waitError(
	dir string, waitErr error, blocked *blockedError, transientErr error, opts options,
) error {
	if !errors.Is(waitErr, context.DeadlineExceeded) {
		return waitErr
	}
	// A transient file error that persisted until the deadline may never
	// have let this process reach the lock, so it reports itself.
	if transientErr != nil {
		return transientErr
	}
	if blocked != nil && blocked.markerPath != "" {
		return &OlderVersionError{
			Path: dir, MarkerPath: blocked.markerPath, UnlockCommand: opts.unlockCommand,
		}
	}

	return l.inUseError(dir, blocked)
}

func (l *osLocker) inUseError(dir string, blocked *blockedError) *InUseError {
	inUse := &InUseError{Path: dir}
	if blocked != nil && blocked.lockPath != "" {
		inUse.Holders = l.sys.liveHolders(blocked.lockPath)
	}

	return inUse
}

func (l *osLocker) tryLock(
	dir, resolved string, folder locksFolder, mode Mode, honorMarkers bool,
) (*heldLock, error) {
	for range changedAttempts {
		held, err := l.tryLockOnce(dir, resolved, folder, mode, honorMarkers)
		if !errors.Is(err, errChanged) {
			return held, err
		}
	}

	return nil, &blockedError{}
}

func (l *osLocker) tryLockOnce(
	dir, resolved string, folder locksFolder, mode Mode, honorMarkers bool,
) (*heldLock, error) {
	name, err := l.sys.lockName(resolved)
	if err != nil {
		return nil, missingDirectory(dir, err)
	}
	file, lockPath, err := l.openAndLock(dir, folder, name.name, mode)
	if err != nil {
		return nil, err
	}

	held := &heldLock{
		file:     file,
		folder:   folder,
		lockPath: lockPath,
		dir:      resolved,
		identity: name.identity,
		mode:     mode,
	}
	err = l.verify(held)
	if err == nil && honorMarkers {
		err = blockingMarker(held)
	}
	if err != nil {
		if releaseErr := l.release(held); releaseErr != nil {
			return nil, errors.Join(err, releaseErr)
		}

		return nil, missingDirectory(dir, err)
	}

	return held, nil
}

func (l *osLocker) openAndLock(
	dir string, folder locksFolder, name string, mode Mode,
) (*os.File, string, error) {
	if err := os.MkdirAll(folder.path, dirPerm); err != nil {
		return nil, "", err
	}
	lockPath := filepath.Join(folder.path, name+lockFileSuffix)
	file, err := l.sys.openLockFile(lockPath)
	if err != nil {
		return nil, "", err
	}
	if folder.sticky {
		if err := ensureSticky(file); err != nil {
			return nil, "", errors.Join(err, file.Close())
		}
	}
	if l.sys.beforeLock != nil {
		l.sys.beforeLock(lockPath)
	}

	if err := l.sys.tryLock(file, mode == Exclusive); err != nil {
		_ = file.Close()
		if errors.Is(err, filelock.ErrWouldBlock) {
			return nil, "", &blockedError{lockPath: lockPath}
		}
		if errors.Is(err, filelock.ErrUnsupported) {
			return nil, "", l.noLockSupportError(dir, err)
		}

		return nil, "", err
	}

	return file, lockPath, nil
}

// verify makes sure that the locked file is still the lock file of the
// directory: a holder that removed the lock file, or a directory replaced
// after the lock file was opened, leaves a lock that excludes nobody.
func (l *osLocker) verify(held *heldLock) error {
	current, err := l.ownsLockFile(held)
	if err != nil {
		return err
	}
	if !current {
		return errChanged
	}

	state, err := l.directoryState(held)
	switch {
	case err != nil:
		return err
	case state == directoryMissing:
		return fs.ErrNotExist
	case state == directoryReplaced:
		return errChanged
	default:
		return nil
	}
}

func (*osLocker) ownsLockFile(held *heldLock) (bool, error) {
	opened, err := held.file.Stat()
	if err != nil {
		return false, err
	}
	named, err := os.Stat(held.lockPath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}

	return os.SameFile(opened, named), nil
}

func (l *osLocker) directoryState(held *heldLock) (directoryState, error) {
	info, err := os.Stat(held.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return directoryMissing, nil
	} else if err != nil {
		return directoryPresent, err
	}
	if !info.IsDir() {
		return directoryMissing, nil
	}
	if held.identity == "" {
		return directoryPresent, nil
	}

	identity, err := l.sys.identity(held.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return directoryMissing, nil
	} else if err != nil {
		return directoryPresent, err
	}
	if identity != held.identity {
		return directoryReplaced, nil
	}

	return directoryPresent, nil
}

func blockingMarker(held *heldLock) error {
	markers, err := markerPaths(held.dir)
	if err != nil {
		return err
	}
	if len(markers) > 0 {
		return &blockedError{lockPath: held.lockPath, markerPath: markers[0]}
	}

	return nil
}

func (l *osLocker) record(held *heldLock) error {
	start, _ := l.ownStart()
	path, err := writeHolderRecord(held.lockPath, holderRecord{
		Command: l.currentCommand(),
		PID:     l.sys.pid,
		Started: start.time,
		StartID: start.id,
	}, held.folder.sticky)
	if err != nil {
		return err
	}
	held.recordPath = path
	l.sys.liveHolders(held.lockPath)

	return nil
}

// release unlocks before closing, because a child process forked meanwhile
// shares the open file until it executes and would keep holding the lock
// after a plain close. A lock file is removed only by an exclusive holder,
// which waiters notice in verify.
func (l *osLocker) release(held *heldLock) error {
	var errs []error
	if held.recordPath != "" {
		errs = append(errs, l.removeRetrying(held.recordPath))
	}
	if held.mode == Exclusive {
		errs = append(errs, l.removeLockFileOfGoneDirectory(held))
	}
	errs = append(errs, filelock.Unlock(held.file), held.file.Close())

	return errors.Join(errs...)
}

func (l *osLocker) releaseAll(locks []*heldLock) error {
	var errs []error
	for _, lock := range slices.Backward(locks) {
		errs = append(errs, l.release(lock))
	}

	return errors.Join(errs...)
}

func (l *osLocker) removeLockFileOfGoneDirectory(held *heldLock) error {
	state, err := l.directoryState(held)
	if err != nil || state == directoryPresent {
		return err
	}
	owned, err := l.ownsLockFile(held)
	if err != nil || !owned {
		return err
	}

	return l.removeRetrying(held.lockPath)
}

func (l *osLocker) removeRetrying(path string) error {
	deadline := time.Now().Add(releaseTimeout)
	for {
		err := os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil || !l.sys.isTransient(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(retryInterval)
	}
}

func ensureSticky(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSticky != 0 {
		return nil
	}

	return file.Chmod(filePerm | os.ModeSticky)
}

// resolveExistingPrefix resolves the symbolic links of the longest existing
// prefix of path, so a directory created at path later resolves to the same
// result.
func resolveExistingPrefix(path string) (string, error) {
	current, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rest := ""
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(resolved, rest), nil
		}
		parent := filepath.Dir(current)
		if !errors.Is(err, fs.ErrNotExist) || parent == current {
			return "", err
		}
		rest = filepath.Join(filepath.Base(current), rest)
		current = parent
	}
}

func missingDirectory(dir string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return &MissingDirectoryError{Path: dir}
	}

	return err
}

func withTimeoutIfMissing(
	ctx context.Context, timeout time.Duration,
) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() { /* no-op: the caller's context owns its cancellation */ }
	}

	return context.WithTimeout(ctx, timeout)
}

func sleepWithContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
