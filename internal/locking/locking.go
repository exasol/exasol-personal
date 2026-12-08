// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

// Package locking coordinates launcher processes that use the same directory,
// such as a deployment directory or the resource cache, with operating
// system file locks that end with the process holding them.
package locking

import (
	"context"
	"errors"
	"sync"
)

// Mode selects shared or exclusive access to a directory.
type Mode int

const (
	// Shared access coexists with other shared access.
	Shared Mode = iota + 1
	// Exclusive access excludes every other access.
	Exclusive
)

// Locker locks directories for this process.
type Locker interface {
	// Lock locks dir in mode. It waits while another launcher holds a
	// conflicting lock, until ctx ends or, if ctx has no deadline, for a short
	// default time.
	Lock(ctx context.Context, dir string, mode Mode, opts ...Option) (*Handle, error)
	// ClearOlderVersionLocks removes the locks that older launcher versions
	// left in dir and reports whether it removed one. It fails with an
	// InUseError without waiting while a launcher of this version holds dir.
	ClearOlderVersionLocks(dir string) (bool, error)
	// Inspect reports without waiting who holds dir. It takes the exclusive
	// lock for a moment to find out, so it never reports a stale lock.
	Inspect(dir string) (State, error)
	// SetCommand sets the command, such as "exasol shell", that later locks
	// report to other launchers as their holder.
	SetCommand(command string)
}

// State describes who holds a directory.
type State struct {
	// InUse reports that a launcher of this version holds the directory.
	InUse bool
	// Holders lists those holders that are still running and could be
	// identified.
	Holders []Holder
	// MarkerPath is a lock marker that an older launcher version left in the
	// directory, or empty.
	MarkerPath string
}

// Option adjusts a single lock request.
type Option func(*options)

type options struct {
	unlockCommand string
	onWait        func()
	destination   string
	noWait        bool
}

// UnlockCommand names the command that removes locks of older launcher
// versions on the directory, for OlderVersionError.
func UnlockCommand(command string) Option {
	return func(o *options) {
		o.unlockCommand = command
	}
}

// OnWait calls notify once if Lock has to wait for another launcher.
func OnWait(notify func()) Option {
	return func(o *options) {
		o.onWait = notify
	}
}

// NoWait makes Lock fail at once with an InUseError or OlderVersionError
// instead of waiting while another launcher holds the directory.
func NoWait() Option {
	return func(o *options) {
		o.noWait = true
	}
}

// MovingTo keeps the lock in effect while the caller renames the locked
// directory to destination, which need not exist yet. A lock file named after
// the directory's identity follows the rename; where lock files are named
// after paths, Lock also locks destination's path.
func MovingTo(destination string) Option {
	return func(o *options) {
		o.destination = destination
	}
}

func applyOptions(opts []Option) options {
	var result options
	for _, opt := range opts {
		opt(&result)
	}

	return result
}

// Handle is a held lock.
type Handle struct {
	once    sync.Once
	release func() error
	err     error
}

// Release releases the lock. Calls after the first return the first result.
func (h *Handle) Release() error {
	h.once.Do(func() {
		if h.release != nil {
			h.err = h.release()
		}
	})

	return h.err
}

type lockerContextKey struct{}

// NewContext returns a copy of ctx carrying locker as the process's locker,
// retrievable via FromContext.
func NewContext(ctx context.Context, locker Locker) context.Context {
	return context.WithValue(ctx, lockerContextKey{}, locker)
}

// FromContext returns the locker attached to ctx by NewContext. It panics if
// none is attached: every real code path runs under a context that Execute()
// (or a test) has already populated.
func FromContext(ctx context.Context) Locker {
	locker, ok := ctx.Value(lockerContextKey{}).(Locker)
	if !ok {
		panic("locking: no Locker attached to context")
	}

	return locker
}

// With runs function while the locker attached to ctx holds dir in mode.
func With(
	ctx context.Context, dir string, mode Mode, function func() error, opts ...Option,
) (err error) {
	handle, err := FromContext(ctx).Lock(ctx, dir, mode, opts...)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, handle.Release())
	}()

	return function()
}

// NewDisabledLocker returns a locker that never waits and never locks. It
// still reports and clears locks of older launcher versions.
func NewDisabledLocker() Locker {
	return disabledLocker{}
}

type disabledLocker struct{}

func (disabledLocker) Lock(context.Context, string, Mode, ...Option) (*Handle, error) {
	return &Handle{}, nil
}

func (disabledLocker) ClearOlderVersionLocks(dir string) (bool, error) {
	return removeMarkers(dir)
}

func (disabledLocker) Inspect(dir string) (State, error) {
	markers, err := markerPaths(dir)
	if err != nil || len(markers) == 0 {
		return State{}, err
	}

	return State{MarkerPath: markers[0]}, nil
}

func (disabledLocker) SetCommand(string) {
	// The disabled locker writes no holder records, which name the command.
}
