// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

const archiveOwnershipDir = ".exasol-launcher-bucketfs-archive"

func recordArchiveOwnership(bucket *os.Root, archive, extraction string) error {
	ownership := filepath.Join(extraction, archiveOwnershipDir)
	if err := bucket.Mkdir(ownership, tempDirMode); err != nil {
		return err
	}
	if err := bucket.Link(archive, filepath.Join(ownership, "source")); err != nil {
		return err
	}
	extracted, err := bucket.OpenRoot(extraction)
	if err != nil {
		return err
	}
	defer extracted.Close()

	// Hard links identify the files created by extraction even if a later
	// upload replaces one with byte-for-byte identical content.
	return fs.WalkDir(extracted.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == archiveOwnershipDir {
			return fs.SkipDir
		}

		source := filepath.FromSlash(path)
		tracked := filepath.Join(archiveOwnershipDir, "members", source)
		if entry.IsDir() {
			return extracted.Mkdir(tracked, tempDirMode)
		}

		return extracted.Link(source, tracked)
	})
}

func removeArchive(bucket *os.Root, target string, info fs.FileInfo, extraction string) error {
	directory, err := bucket.Lstat(extraction)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !directory.IsDir()) {
		return bucket.Remove(target)
	}
	if err != nil {
		return err
	}

	ownership := filepath.Join(extraction, archiveOwnershipDir)
	source, err := bucket.Lstat(filepath.Join(ownership, "source"))
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !os.SameFile(info, source)) {
		return bucket.Remove(target)
	}
	if err != nil {
		return err
	}

	members, directories, err := ownedArchiveEntries(bucket, ownership, extraction)
	if err != nil {
		return err
	}
	members = append(members, archiveEntry{target: ownership, exists: true})
	archive := archiveEntry{target: target, exists: true}
	if err := updateArchive(bucket, archive, members...); err != nil {
		return err
	}

	// Remove only empty directories. Independently uploaded files keep their directories.
	for _, directory := range slices.Backward(directories) {
		_ = bucket.Remove(directory)
	}

	return nil
}

func ownedArchiveEntries(bucket *os.Root, ownership, extraction string) (
	[]archiveEntry, []string, error,
) {
	tracked, err := bucket.OpenRoot(filepath.Join(ownership, "members"))
	if err != nil {
		return nil, nil, err
	}
	defer tracked.Close()

	var members []archiveEntry
	var directories []string
	err = fs.WalkDir(tracked.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		target := filepath.Join(extraction, filepath.FromSlash(path))
		current, err := bucket.Lstat(target)
		if entry.IsDir() {
			if errors.Is(err, fs.ErrNotExist) || (err == nil && !current.IsDir()) {
				return fs.SkipDir
			}
			if err != nil {
				return err
			}
			directories = append(directories, target)

			return nil
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		link, err := entry.Info()
		if err != nil {
			return err
		}
		if os.SameFile(link, current) {
			members = append(members, archiveEntry{target: target, exists: true})
		}

		return nil
	})

	return members, directories, err
}
