// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/launcherpaths"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/util"
	"github.com/google/uuid"
)

const (
	machineIDLength   = 32
	machineIDFileMode = 0o600
)

func launcherMachineID(ctx context.Context) string {
	path, err := launcherpaths.MachineIDFilePath()
	if err == nil {
		var id string
		if id, err = readOrCreateMachineID(ctx, path); err == nil {
			return id
		}
	}
	slog.Debug("machine id unavailable", "error", err)

	return ""
}

func readOrCreateMachineID(ctx context.Context, path string) (string, error) {
	if id, err := readMachineID(path); !errors.Is(err, fs.ErrNotExist) {
		return id, err
	}
	dir := filepath.Dir(path)
	if err := util.EnsureDir(dir); err != nil {
		return "", err
	}

	var machineID string
	err := locking.With(ctx, dir, locking.Exclusive, func() error {
		var readErr error
		machineID, readErr = readMachineID(path)
		if !errors.Is(readErr, fs.ErrNotExist) {
			return readErr
		}
		machineID = hashMachineIDSource(uuid.NewString())

		return config.WriteFileAtomically(path, []byte(machineID+"\n"), machineIDFileMode)
	})
	if err != nil {
		if id, readErr := readMachineID(path); readErr == nil {
			return id, nil
		}

		return "", err
	}

	return machineID, nil
}

func hashMachineIDSource(source string) string {
	sum := sha256.Sum256([]byte(source))

	return hex.EncodeToString(sum[:])[:machineIDLength]
}

func readMachineID(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	machineID := strings.TrimSpace(string(content))
	if !isMachineID(machineID) {
		return "", fmt.Errorf("invalid machine id in %s", path)
	}

	return machineID, nil
}

func isMachineID(value string) bool {
	if len(value) != machineIDLength {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}

	return true
}
