// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/locking"
)

// runDiagUnlock runs `exasol diag unlock` on dir and returns its standard
// error and error.
func runDiagUnlock(t *testing.T, dir string) (string, error) {
	t.Helper()

	previous := commonFlags.DeploymentDir
	commonFlags.DeploymentDir = dir
	t.Cleanup(func() { commonFlags.DeploymentDir = previous })
	cmd := *unlockCmd
	cmd.SetContext(withTestLocker(t.Context()))
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	resetTerminalMessages()
	err := cmd.RunE(&cmd, nil)
	writeTerminalMessages(terminalConfig{stdout: &stdout, stderr: &stderr, showCallsToAction: true})
	if stdout.Len() > 0 {
		t.Fatalf("expected no stdout, got %q", stdout.String())
	}

	return stderr.String(), err
}

//nolint:paralleltest // mutates global flags, terminal message queues, and env
func TestDiagUnlockRemovesAnOlderVersionLockAndSaysSo(t *testing.T) {
	// Given a deployment lock that an older launcher version left
	setTestHome(t, t.TempDir())
	dir := t.TempDir()
	marker := filepath.Join(dir, ".dirmutex.shared.2")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	// When
	stderr, err := runDiagUnlock(t, dir)
	// Then
	if err != nil {
		t.Fatalf("expected diag unlock to succeed, got %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("expected the marker to be removed, got %v", statErr)
	}
	if !strings.Contains(stderr, "Removed the deployment lock of an older launcher version") {
		t.Fatalf("expected the removal on stderr, got %q", stderr)
	}
}

//nolint:paralleltest // mutates global flags, terminal message queues, and env
func TestDiagUnlockSaysThatThereWasNoLockToRemove(t *testing.T) {
	// Given a deployment without a lock of an older launcher version
	setTestHome(t, t.TempDir())

	// When
	stderr, err := runDiagUnlock(t, t.TempDir())
	// Then
	if err != nil {
		t.Fatalf("expected diag unlock to succeed, got %v", err)
	}
	if !strings.Contains(stderr, "There was no deployment lock") {
		t.Fatalf("expected the absence of a lock on stderr, got %q", stderr)
	}
}

//nolint:paralleltest // mutates global flags, terminal message queues, and env
func TestDiagUnlockFailsWhileThisVersionUsesTheDeployment(t *testing.T) {
	// Given a shell of this version uses a deployment
	setTestHome(t, t.TempDir())
	dir := t.TempDir()
	shell := locking.NewOSLocker()
	shell.SetCommand("exasol shell")
	handle, err := shell.Lock(t.Context(), dir, locking.Shared)
	if err != nil {
		t.Fatalf("lock the deployment: %v", err)
	}
	t.Cleanup(func() { _ = handle.Release() })

	// When
	_, err = runDiagUnlock(t, dir)

	// Then
	if _, inUse := errors.AsType[*locking.InUseError](err); !inUse {
		t.Fatalf("expected an in-use error, got %v", err)
	}
	if !strings.Contains(err.Error(), "`exasol shell`") {
		t.Fatalf("expected the holder in the error, got %v", err)
	}
}

func TestDiagUnlockHelpWarnsAboutOlderLauncherVersions(t *testing.T) {
	t.Parallel()

	if !strings.Contains(unlockCmd.Long,
		"cannot detect whether an older launcher version is still running") {
		t.Fatalf("expected diag unlock warning, got %q", unlockCmd.Long)
	}
}
