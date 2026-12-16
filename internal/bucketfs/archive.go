// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var ErrUnsafeArchive = errors.New("archive contains an unsafe member")

const localExecutableMode = 0o755

type archiveFormat int

const (
	archiveTar archiveFormat = iota + 1
	archiveTarGzip
	archiveZip
)

var archiveSuffixes = []struct {
	suffix string
	format archiveFormat
}{
	{".tar.gz", archiveTarGzip},
	{".tgz", archiveTarGzip},
	{".tar", archiveTar},
	{".zip", archiveZip},
}

// archiveBaseName returns the name of the directory BucketFS extracts an
// archive into, which is its name without the archive extension.
func archiveBaseName(name string) (string, archiveFormat, bool) {
	lower := strings.ToLower(name)
	for _, candidate := range archiveSuffixes {
		if strings.HasSuffix(lower, candidate.suffix) && len(name) > len(candidate.suffix) {
			return name[:len(name)-len(candidate.suffix)], candidate.format, true
		}
	}

	return "", 0, false
}

// extractArchive extracts the archive at source into a new temporary directory
// inside parent and returns that directory.
func extractArchive(
	ctx context.Context,
	source string,
	format archiveFormat,
	parent string,
) (string, error) {
	staging, err := os.MkdirTemp(parent, tempFilePrefix+"*")
	if err != nil {
		return "", err
	}
	//nolint:gosec // The UDF user must traverse the published extraction directory.
	if err := os.Chmod(staging, localDirMode); err != nil {
		_ = os.RemoveAll(staging)

		return "", err
	}

	err = extractInto(ctx, source, format, staging)
	if err != nil {
		_ = os.RemoveAll(staging)

		return "", err
	}

	return staging, nil
}

// extractInto writes the archive members through an os.Root, so no member can
// be created outside dest.
func extractInto(ctx context.Context, source string, format archiveFormat, dest string) error {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()

	if format == archiveZip {
		return extractZip(ctx, source, root)
	}

	return extractTar(ctx, source, format == archiveTarGzip, root)
}

func extractTar(ctx context.Context, source string, gzipped bool, dest *os.Root) error {
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()

	var reader io.Reader = file
	if gzipped {
		gzipReader, err := gzip.NewReader(file)
		if err != nil {
			return err
		}
		defer gzipReader.Close()
		reader = gzipReader
	}

	archive := tar.NewReader(reader)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		switch header.Typeflag {
		case tar.TypeDir:
			err = extractDir(dest, header.Name)
		case tar.TypeReg:
			err = extractFile(ctx, dest, header.Name, header.FileInfo().Mode(), archive)
		case tar.TypeXGlobalHeader:
			continue
		default:
			err = unsupportedMemberError(header.Name)
		}
		if err != nil {
			return err
		}
	}
}

func extractZip(ctx context.Context, source string, dest *os.Root) error {
	archive, err := zip.OpenReader(source)
	if err != nil {
		return err
	}
	defer archive.Close()

	for _, member := range archive.File {
		mode := member.Mode()
		switch {
		case mode.IsDir():
			err = extractDir(dest, member.Name)
		case mode.IsRegular():
			err = extractZipFile(ctx, dest, member)
		default:
			err = unsupportedMemberError(member.Name)
		}
		if err != nil {
			return err
		}
	}

	return nil
}

func extractZipFile(ctx context.Context, dest *os.Root, member *zip.File) error {
	content, err := member.Open()
	if err != nil {
		return err
	}
	defer content.Close()

	return extractFile(ctx, dest, member.Name, member.Mode(), content)
}

func extractDir(dest *os.Root, name string) error {
	target, err := memberPath(name)
	if err != nil {
		return err
	}

	return mkdirAllTraversable(dest, target)
}

func extractFile(
	ctx context.Context,
	dest *os.Root,
	name string,
	mode fs.FileMode,
	content io.Reader,
) error {
	target, err := memberPath(name)
	if err != nil {
		return err
	}
	if err := mkdirAllTraversable(dest, filepath.Dir(target)); err != nil {
		return err
	}

	fileMode := fs.FileMode(localFileMode)
	if mode&0o111 != 0 {
		fileMode = localExecutableMode
	}

	file, err := dest.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, fileMode)
	if err != nil {
		return err
	}
	if _, err := copyContext(ctx, file, content); err != nil {
		_ = file.Close()

		return err
	}
	if err := file.Chmod(fileMode); err != nil {
		_ = file.Close()

		return err
	}

	return file.Close()
}

// memberPath maps an archive member name to a path relative to the extraction
// directory, rejecting names that would leave it.
func memberPath(name string) (string, error) {
	cleaned := strings.TrimPrefix(strings.TrimSuffix(name, "/"), "./")
	cleaned = filepath.FromSlash(cleaned)
	if cleaned == "" || cleaned == "." {
		return ".", nil
	}
	if !filepath.IsLocal(cleaned) || strings.Contains(name, `\`) {
		return "", fmt.Errorf("%w: %s leaves the extraction directory", ErrUnsafeArchive, name)
	}

	return filepath.Clean(cleaned), nil
}

func unsupportedMemberError(name string) error {
	return fmt.Errorf("%w: %s is not a regular file or directory", ErrUnsafeArchive, name)
}

func mkdirAllTraversable(root *os.Root, dir string) error {
	if dir == "." {
		return nil
	}

	current := ""
	for component := range strings.SplitSeq(dir, string(filepath.Separator)) {
		current = filepath.Join(current, component)
		info, err := root.Lstat(current)
		if err == nil && info.IsDir() {
			continue
		}
		if err == nil {
			return fmt.Errorf("%w: %s is both a file and a directory", ErrUnsafeArchive, current)
		}
		if err := root.Mkdir(current, localDirMode); err != nil {
			return err
		}
		if err := root.Chmod(current, localDirMode); err != nil {
			return err
		}
	}

	return nil
}

type archiveEntry struct {
	target string
	staged string
	exists bool
}

type archiveMove struct {
	from string
	to   string
}

// Keep the old archive and extracted directory together until both changes succeed.
func updateArchive(archive, directory archiveEntry) error {
	backup, err := os.MkdirTemp(filepath.Dir(archive.target), tempFilePrefix+"*")
	if err != nil {
		return err
	}

	moves := []archiveMove{}
	for _, entry := range []archiveEntry{archive, directory} {
		if entry.exists {
			saved := filepath.Join(backup, filepath.Base(entry.target))
			moves = append(moves, archiveMove{entry.target, saved})
		}
	}
	for _, entry := range []archiveEntry{archive, directory} {
		if entry.staged != "" {
			moves = append(moves, archiveMove{entry.staged, entry.target})
		}
	}

	for i, move := range moves {
		if err := os.Rename(move.from, move.to); err != nil {
			if restoreErr := restoreArchive(moves[:i]); restoreErr != nil {
				return errors.Join(err, fmt.Errorf(
					"archive recovery failed; check %s: %w", backup, restoreErr,
				))
			}

			return errors.Join(err, os.Remove(backup))
		}
	}

	if err := os.RemoveAll(backup); err != nil {
		return fmt.Errorf(
			"archive change completed but could not remove backup %s: %w", backup, err,
		)
	}

	return nil
}

func restoreArchive(moves []archiveMove) error {
	for _, move := range slices.Backward(moves) {
		if err := os.Rename(move.to, move.from); err != nil {
			return err
		}
	}

	return nil
}
