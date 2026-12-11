// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"fmt"
	"io/fs"
	"strings"
	"time"
)

const (
	startTimeLayout = "2006-01-02 15:04:05"

	networkFilesystemHelp = "https://exasol.github.io/exasol-personal/latest/troubleshooting/" +
		"#deployments-on-a-network-filesystem"
)

// Holder describes a running launcher process that holds a lock.
type Holder struct {
	Command string
	PID     int
	Started time.Time
}

func (h Holder) String() string {
	description := fmt.Sprintf("`%s` (process %d", h.Command, h.PID)
	if !h.Started.IsZero() {
		//nolint:gosmopolitan // Users read start times in their own time zone.
		description += ", started " + h.Started.Local().Format(startTimeLayout)
	}

	return description + ")"
}

// InUseError reports that other launcher processes hold a conflicting lock.
// Holders lists those that are still running and could be identified.
type InUseError struct {
	Path    string
	Holders []Holder
}

func (e *InUseError) Error() string {
	switch len(e.Holders) {
	case 0:
		return e.Path + " is in use by another launcher command. " +
			"Wait for it to finish or stop it, then try again."
	case 1:
		return fmt.Sprintf(
			"%s is in use by %s. Wait for it to finish or stop it, then try again.",
			e.Path, e.Holders[0],
		)
	default:
		lines := []string{e.Path + " is in use by other launcher commands:"}
		for _, holder := range e.Holders {
			lines = append(lines, "  "+holder.String())
		}
		lines = append(lines, "Wait for them to finish or stop them, then try again.")

		return strings.Join(lines, "\n")
	}
}

// OlderVersionError reports a lock marker that an older launcher version
// created in the directory.
type OlderVersionError struct {
	Path          string
	MarkerPath    string
	UnlockCommand string
}

func (e *OlderVersionError) Error() string {
	removal := "remove " + e.MarkerPath
	if e.UnlockCommand != "" {
		removal = fmt.Sprintf("remove the lock with `%s`", e.UnlockCommand)
	}

	return fmt.Sprintf(
		"%s is locked by an older launcher version through %s. "+
			"Wait for that launcher to finish. If no older launcher version is running, %s.",
		e.Path, e.MarkerPath, removal,
	)
}

// NoLockSupportError reports that the launcher found no local folder whose
// file system supports file locks. LocksDirUnsupported leaves out
// LocksDirEnvVar on systems that reject it.
type NoLockSupportError struct {
	Path                string
	Err                 error
	LocksDirUnsupported bool
}

func (e *NoLockSupportError) Error() string {
	keepLocking := ""
	if !e.LocksDirUnsupported {
		keepLocking = "To keep locking, set " + LocksDirEnvVar + " to a folder on a local disk. "
	}

	return fmt.Sprintf(
		"Cannot lock %s because launcher locks need a local folder with file lock support: %v.\n"+
			"%sTo run without locks, run one launcher command at a time with --no-lock, "+
			"or set EXASOL_LAUNCHER_NO_LOCK=1. See %s",
		e.Path, e.Err, keepLocking, networkFilesystemHelp,
	)
}

func (e *NoLockSupportError) Unwrap() error {
	return e.Err
}

// LocksDirError reports that the folder LocksDirEnvVar sets cannot hold lock
// files, or, if Unsupported, that the system does not accept the variable.
type LocksDirError struct {
	Path        string
	Reason      string
	Unsupported bool
}

func (e *LocksDirError) Error() string {
	if e.Unsupported {
		return LocksDirEnvVar + " is not supported on Windows, where the launcher keeps its " +
			"locks in its own folder below %LOCALAPPDATA%. Unset it."
	}

	return fmt.Sprintf(
		"%s is set to %s, which %s. Set it to an existing folder on a local disk, or unset it.",
		LocksDirEnvVar, e.Path, e.Reason,
	)
}

// MissingDirectoryError reports that the directory to lock does not exist,
// or stopped existing while it was being locked.
type MissingDirectoryError struct {
	Path string
}

func (e *MissingDirectoryError) Error() string {
	return "directory " + e.Path + " does not exist"
}

func (*MissingDirectoryError) Unwrap() error {
	return fs.ErrNotExist
}
