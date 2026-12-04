// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	return string(content)
}

func TestMergeFilesLetsLaterPresetReplaceFile(t *testing.T) {
	t.Parallel()

	// Given
	first, second, deployment := t.TempDir(), t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(first, "files", "root", "etc", "motd"), "first")
	writeTestFile(t, filepath.Join(first, "files", "root", "etc", "issue"), "issue")
	writeTestFile(t, filepath.Join(second, "files", "root", "etc", "motd"), "second")
	target := filepath.Join(deployment, "files")

	// When
	err := MergeFiles(target, []string{first, t.TempDir(), second})
	// Then
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if got := readTestFile(t, filepath.Join(target, "root", "etc", "motd")); got != "second" {
		t.Fatalf("motd = %q, want the later preset's content", got)
	}
	if got := readTestFile(t, filepath.Join(target, "root", "etc", "issue")); got != "issue" {
		t.Fatalf("issue = %q, want the earlier preset's file", got)
	}
}

func TestMergeFilesRegeneratesAfterChange(t *testing.T) {
	t.Parallel()

	// Given
	preset, deployment := t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(preset, "files", "vars.json"), `{"size": 1}`)
	writeTestFile(t, filepath.Join(preset, "files", "old.txt"), "old")
	target := filepath.Join(deployment, "files")
	if err := MergeFiles(target, []string{preset}); err != nil {
		t.Fatalf("first merge: %v", err)
	}
	writeTestFile(t, filepath.Join(preset, "files", "vars.json"), `{"size": 3}`)
	if err := os.Remove(filepath.Join(preset, "files", "old.txt")); err != nil {
		t.Fatalf("remove file: %v", err)
	}

	// When
	err := MergeFiles(target, []string{preset})
	// Then
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if got := readTestFile(t, filepath.Join(target, "vars.json")); got != `{"size": 3}` {
		t.Fatalf("vars.json = %q, want the changed content", got)
	}
	if _, err := os.Stat(filepath.Join(target, "old.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old.txt stat = %v, want it removed", err)
	}
}
