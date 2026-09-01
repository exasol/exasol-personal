// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package resource

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileSource_Handles(t *testing.T) {
	t.Parallel()

	// Given
	src := FileSource{}
	cases := map[string]bool{
		"file:///tmp/some/path":              true,
		"file:///tmp/preset.tar.gz":          true,
		"/tmp/some/local/path":               true,
		"relative/path":                      true,
		"./some/file":                        true,
		"git@github.com:org/repo.git":        false,
		"https://example.com/archive.tar.gz": false,
		"http://example.com/archive.tar.gz":  false,
		"git://github.com/org/repo.git":      false,
	}

	for url, want := range cases {
		// When
		got := src.Handles(Locator{URL: url})

		// Then
		if got != want {
			t.Errorf("Handles(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestFileSource_Probe_ReportsPathInPlace(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()
	names := []string{"preset.tar.gz", "tool.zip", "launcher"}
	paths := make([]string, 0, len(names)+1)
	paths = append(paths, dir)
	for _, name := range names {
		filePath := filepath.Join(dir, name)
		if err := os.WriteFile(filePath, []byte("content"), filePerm); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		paths = append(paths, filePath)
	}

	for _, path := range paths {
		// When
		probe, err := FileSource{}.Probe(context.Background(), Locator{URL: "file://" + path})
		if err != nil {
			t.Fatalf("Probe(%s): %v", path, err)
		}

		// Then
		if probe.Local != path {
			t.Fatalf("Probe(%s) local = %q", path, probe.Local)
		}
	}
}

func TestFileSource_Probe_MissingPathReturnsError(t *testing.T) {
	t.Parallel()

	// Given
	src := FileSource{}

	// When
	_, err := src.Probe(context.Background(), Locator{URL: "file:///nonexistent/path"})

	// Then
	if err == nil {
		t.Fatal("expected error for missing path")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFileSource_Probe_ChangedArchiveChangesIdentity(t *testing.T) {
	t.Parallel()

	// Given
	archive := filepath.Join(t.TempDir(), "preset.tar.gz")
	if err := os.WriteFile(archive, []byte("first"), filePerm); err != nil {
		t.Fatalf("write: %v", err)
	}
	src := FileSource{}
	loc := Locator{URL: "file://" + archive}

	// When
	before, err := src.Probe(context.Background(), loc)
	if err != nil {
		t.Fatalf("first probe: %v", err)
	}

	// Changing size avoids coarse filesystem timestamp resolution.
	if err := os.WriteFile(archive, []byte("second and longer"), filePerm); err != nil {
		t.Fatalf("rewrite: %v", err)
	}

	after, err := src.Probe(context.Background(), loc)
	if err != nil {
		t.Fatalf("second probe: %v", err)
	}

	// Then
	if before.Identity == after.Identity {
		t.Fatalf("expected identity to change, both were %q", before.Identity)
	}
}

func TestFileSource_Probe_UnchangedArchiveKeepsIdentity(t *testing.T) {
	t.Parallel()

	// Given
	archive := filepath.Join(t.TempDir(), "preset.tar.gz")
	if err := os.WriteFile(archive, []byte("stable"), filePerm); err != nil {
		t.Fatalf("write: %v", err)
	}
	src := FileSource{}
	loc := Locator{URL: "file://" + archive}

	// When
	first, err := src.Probe(context.Background(), loc)
	if err != nil {
		t.Fatalf("first probe: %v", err)
	}
	second, err := src.Probe(context.Background(), loc)
	if err != nil {
		t.Fatalf("second probe: %v", err)
	}

	// Then
	if first.Identity != second.Identity {
		t.Fatalf("identity %q then %q", first.Identity, second.Identity)
	}
}
