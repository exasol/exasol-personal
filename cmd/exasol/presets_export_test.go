// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/presets"
)

func TestRequireEmptyDir_ErrOnMissingDir(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	target := filepath.Join(base, "new")

	err := requireEmptyDir(target)
	if err == nil {
		t.Fatal("expected error")
	}
	// Must not create anything implicitly.
	if _, statErr := os.Stat(target); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected directory to not exist, got stat err: %v", statErr)
	}
}

func TestRequireEmptyDir_ErrOnNonEmptyDir(t *testing.T) {
	t.Parallel()

	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "file.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("failed to create file: %v", err)
	}

	err := requireEmptyDir(target)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestExportEmbeddedPresetWritesManifest(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t)
	target := t.TempDir()

	// When
	err := exportEmbeddedPreset(ctx, "ubuntu", target)
	// Then
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, presets.ManifestFilename)); err != nil {
		t.Fatalf("expected manifest to exist: %v", err)
	}
}

func TestExportEmbeddedPresetRejectsUnknownPreset(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t)
	target := t.TempDir()

	// When
	err := exportEmbeddedPreset(ctx, "missing", target)

	// Then
	if err == nil || !strings.Contains(err.Error(), `unknown preset "missing"`) {
		t.Fatalf("expected unknown preset error, got: %v", err)
	}
}
