// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package localinstall

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

const (
	// Readable only by its owner for the short time the file exists.
	envFileMode = 0o600
	envDirMode  = 0o700
)

func noCleanup() {
	// Always safe to defer, whether or not a file was written.
}

// prepareEnvDir creates the directory beside the deployment that holds a
// sidecar's environment file, applied record, and volume folders. Volume
// files rely on it to keep other host users out, whatever mode it was created
// with.
func prepareEnvDir(directory RuntimePath) error {
	if directory.HostPath == "" || directory.RuntimePath == "" {
		return errors.New("sidecar runtime was created without an environment directory")
	}
	if err := os.MkdirAll(directory.HostPath, envDirMode); err != nil {
		return fmt.Errorf("prepare environment directory: %w", err)
	}
	//nolint:gosec // Directories need traverse permission.
	if err := os.Chmod(directory.HostPath, envDirMode); err != nil {
		return fmt.Errorf("prepare environment directory: %w", err)
	}

	return nil
}

// Beside the deployment, so a runtime behind a VM boundary reaches it too.
func envFile(directory RuntimePath, name string, values map[string]string) (
	RuntimePath, func(), error,
) {
	content, err := formatEnvFile(values)
	if err != nil {
		return RuntimePath{}, noCleanup, err
	}
	if err := prepareEnvDir(directory); err != nil {
		return RuntimePath{}, noCleanup, err
	}
	path := directory.Join(name + ".env")
	if err := os.WriteFile(path.HostPath, content, envFileMode); err != nil {
		return RuntimePath{}, noCleanup, fmt.Errorf("write environment file: %w", err)
	}

	return path, func() { _ = os.Remove(path.HostPath) }, nil
}

func formatEnvFile(values map[string]string) ([]byte, error) {
	var content bytes.Buffer
	for _, name := range slices.Sorted(maps.Keys(values)) {
		value := values[name]
		if strings.ContainsAny(value, "\n\r\x00") {
			return nil, fmt.Errorf(
				"environment value for %s contains a line break and cannot be passed "+
					"to the container", name,
			)
		}
		_, _ = fmt.Fprintf(&content, "%s=%s\n", name, value)
	}

	return content.Bytes(), nil
}
