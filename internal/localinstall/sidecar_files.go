// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package localinstall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/exasol/exasol-personal/internal/sidecar"
)

const (
	// The owner-only directory above keeps other host users out, so the files
	// are readable by every user the container runs as.
	volumeFileMode    = 0o444
	volumeDirMode     = 0o755
	appliedRecordMode = 0o600
	volumesSuffix     = ".volumes"
	recordSuffix      = ".applied"
)

func (runtime *SidecarRuntime) volumesDir(name string) RuntimePath {
	return runtime.EnvDir.Join(name + volumesSuffix)
}

// writeVolumes replaces the sidecar's volume folders, one per mount, and
// returns the read-only bind mounts that carry them into the container. The
// folders stay while the sidecar runs, because a restarted process reads them
// again.
func (runtime *SidecarRuntime) writeVolumes(
	ctx context.Context, name string, mounts []sidecar.VolumeMount, files []sidecar.File,
) ([]Mount, error) {
	if err := runtime.removeVolumes(name); err != nil || len(mounts) == 0 {
		return nil, err
	}
	if err := prepareEnvDir(runtime.EnvDir); err != nil {
		return nil, fmt.Errorf("sidecar %s: %w", name, err)
	}
	folders := make(map[string]RuntimePath, len(mounts))
	// The umask can narrow created directories, which would lock out a
	// container user other than the owner, so each gets its mode explicitly.
	var directories []string
	result := make([]Mount, 0, len(mounts))
	for index, mount := range mounts {
		folder := runtime.volumesDir(name).Join(strconv.Itoa(index))
		folders[mount.MountPath] = folder
		directories = append(directories, folder.HostPath)
		result = append(result, readOnlyBind(folder.RuntimePath, mount.MountPath))
	}
	writer := &DirectExecutionEnvironment{}
	for _, file := range files {
		relative := filepath.FromSlash(strings.TrimPrefix(file.Path, file.MountPath+"/"))
		folder := folders[file.MountPath].HostPath
		for directory := filepath.Dir(relative); directory != "."; directory = filepath.Dir(
			directory,
		) {
			directories = append(directories, filepath.Join(folder, directory))
		}
		if err := writer.WriteFileAtomically(
			ctx, filepath.Join(folder, relative), []byte(file.Content),
			volumeDirMode, volumeFileMode,
		); err != nil {
			return nil, fmt.Errorf("sidecar %s: write volume file: %w", name, err)
		}
	}
	for _, directory := range directories {
		//nolint:gosec // Container users need to traverse the volume.
		if err := os.MkdirAll(directory, volumeDirMode); err != nil {
			return nil, fmt.Errorf("sidecar %s: prepare volumes: %w", name, err)
		}
		//nolint:gosec // Container users need to traverse the volume.
		if err := os.Chmod(directory, volumeDirMode); err != nil {
			return nil, fmt.Errorf("sidecar %s: prepare volumes: %w", name, err)
		}
	}

	return result, nil
}

// removeVolumes makes the read-only files writable first, because Windows
// refuses to delete a read-only file.
func (runtime *SidecarRuntime) removeVolumes(name string) error {
	if runtime.EnvDir.HostPath == "" {
		return nil
	}
	directory := runtime.volumesDir(name).HostPath
	root, err := os.OpenRoot(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = fs.WalkDir(root.FS(), ".", func(entry string, info fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return root.Chmod(entry, envDirMode)
			}

			return root.Chmod(entry, appliedRecordMode)
		})
		err = errors.Join(err, root.Close())
	}
	if err == nil {
		err = os.RemoveAll(directory)
	}
	if err != nil {
		return fmt.Errorf("sidecar %s: remove volumes: %w", name, err)
	}

	return nil
}

// The record holds a digest of the sensitive values a container was given, so
// a rotated password replaces a container whose definition is unchanged while
// the label stays free of it.
func (runtime *SidecarRuntime) recordPath(name string) string {
	return filepath.Join(runtime.EnvDir.HostPath, name+recordSuffix)
}

func appliedDigest(resolved sidecar.Resolved, files []sidecar.File) string {
	digest := sha256.New()
	for _, variable := range resolved.Container.Env {
		if resolved.Sensitive(variable.Name) {
			_, _ = fmt.Fprintf(digest, "env %s=%s\x00", variable.Name, *variable.Value)
		}
	}
	for _, file := range files {
		_, _ = fmt.Fprintf(digest, "file %s=%s\x00", file.Path, file.Content)
	}

	return hex.EncodeToString(digest.Sum(nil))
}

func appliedValues(resolved sidecar.Resolved, files []sidecar.File) bool {
	return len(files) > 0 || slices.ContainsFunc(
		resolved.Container.Env,
		func(variable sidecar.EnvVar) bool { return resolved.Sensitive(variable.Name) },
	)
}

func (runtime *SidecarRuntime) appliedCurrent(
	name string, resolved sidecar.Resolved, files []sidecar.File,
) (bool, error) {
	tracked := appliedValues(resolved, files)
	if runtime.EnvDir.HostPath == "" {
		return !tracked, nil
	}
	recorded, err := os.ReadFile(runtime.recordPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return !tracked, nil
	}
	if err != nil {
		return false, fmt.Errorf("sidecar %s: read applied record: %w", name, err)
	}

	return tracked && string(recorded) == appliedDigest(resolved, files), nil
}

func (runtime *SidecarRuntime) recordApplied(
	ctx context.Context, name string, resolved sidecar.Resolved, files []sidecar.File,
) error {
	if !appliedValues(resolved, files) {
		return runtime.removeRecord(name)
	}
	if err := prepareEnvDir(runtime.EnvDir); err != nil {
		return fmt.Errorf("sidecar %s: %w", name, err)
	}
	if err := (&DirectExecutionEnvironment{}).WriteFileAtomically(
		ctx, runtime.recordPath(name), []byte(appliedDigest(resolved, files)),
		envDirMode, appliedRecordMode,
	); err != nil {
		return fmt.Errorf("sidecar %s: write applied record: %w", name, err)
	}

	return nil
}

// PruneFiles removes the records and volume folders of sidecars outside
// kept, so a container removed without the launcher leaves nothing behind
// once its sidecar goes.
func (runtime *SidecarRuntime) PruneFiles(kept []string) error {
	if runtime.EnvDir.HostPath == "" {
		return nil
	}
	entries, err := os.ReadDir(runtime.EnvDir.HostPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list sidecar files: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		if name, recorded := strings.CutSuffix(entry.Name(), recordSuffix); recorded &&
			!entry.IsDir() && !slices.Contains(kept, name) {
			failures = append(failures, runtime.removeRecord(name))
		}
		if name, volumes := strings.CutSuffix(entry.Name(), volumesSuffix); volumes &&
			entry.IsDir() && !slices.Contains(kept, name) {
			failures = append(failures, runtime.removeVolumes(name))
		}
	}

	return errors.Join(failures...)
}

func (runtime *SidecarRuntime) removeRecord(name string) error {
	if runtime.EnvDir.HostPath == "" {
		return nil
	}
	err := os.Remove(runtime.recordPath(name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("sidecar %s: remove applied record: %w", name, err)
	}

	return nil
}
