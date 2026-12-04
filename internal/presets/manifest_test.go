// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNameFromLocationUsesLastLocationSegment(t *testing.T) {
	t.Parallel()

	for location, want := range map[string]string{
		"/home/user/presets/my-preset/":             "my-preset",
		"file:///home/user/presets/my-preset":       "my-preset",
		`C:\Users\me\presets\win-preset`:            "win-preset",
		"https://host/presets.git@v1#infra/aws":     "aws",
		"https://host/presets.git#infra/aws/":       "aws",
		"https://host/org/presets.git@v1":           "presets",
		"git@github.com:org/presets.git":            "presets",
		"https://host/downloads/presets-1.0.tar.gz": "presets-1.0",
		"https://host/downloads/bundle.zip":         "bundle",
	} {
		// When
		name, err := NameFromLocation(location)

		// Then
		if err != nil || name != want {
			t.Errorf("NameFromLocation(%q) = %q, %v; want %q", location, name, err, want)
		}
	}
}

func TestNameFromLocationRejectsLocationWithoutName(t *testing.T) {
	t.Parallel()

	// When
	_, err := NameFromLocation("https://host/")

	// Then
	if !errors.Is(err, ErrInvalidPresetName) {
		t.Fatalf("error = %v, want %v", err, ErrInvalidPresetName)
	}
}

func TestValidateNameAcceptsBuiltinAndDependencyNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"aws", "hetzner-network", "group/member"} {
		// When
		err := ValidateName(name)
		// Then
		if err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", name, err)
		}
	}
	for _, name := range []string{"", "..", "a/../b", "/abs", "a b"} {
		// When
		err := ValidateName(name)

		// Then
		if !errors.Is(err, ErrInvalidPresetName) {
			t.Errorf("ValidateName(%q) = %v, want %v", name, err, ErrInvalidPresetName)
		}
	}
}

func TestCheckUniqueNamesNamesTheDuplicate(t *testing.T) {
	t.Parallel()

	// When
	err := CheckUniqueNames([]string{"aws", "ubuntu", "aws"})

	// Then
	if !errors.Is(err, ErrDuplicatePresetName) || !strings.Contains(err.Error(), `"aws"`) {
		t.Fatalf("error = %v, want a duplicate name error naming aws", err)
	}
}

func TestReadManifestParsesEveryField(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()
	manifest := `
name: AWS
description: Deploys on AWS.
compatibility:
  provides: [ubuntu]
variables:
  cluster_size:
    description: Number of nodes.
    default: 1
dependencies: [hetzner-network]
defaults: [ubuntu]
`
	if err := os.WriteFile(
		filepath.Join(dir, ManifestFilename),
		[]byte(manifest),
		0o600,
	); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	// When
	parsed, err := ReadManifest(dir)
	// Then
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if parsed.Name != "AWS" || parsed.Description != "Deploys on AWS." ||
		!slices.Equal(parsed.Compatibility.Provides, []string{"ubuntu"}) ||
		parsed.Variables["cluster_size"].Default != 1 ||
		!slices.Equal(parsed.Dependencies, []string{"hetzner-network"}) ||
		!slices.Equal(parsed.Defaults, []string{"ubuntu"}) {
		t.Fatalf("manifest = %+v, want every field parsed", parsed)
	}
}

func TestReadManifestWithoutFileIsEmpty(t *testing.T) {
	t.Parallel()

	// When
	parsed, err := ReadManifest(t.TempDir())

	// Then
	if err != nil || parsed.Description != "" || len(parsed.Dependencies) != 0 {
		t.Fatalf("manifest = %+v, %v; want an empty manifest", parsed, err)
	}
}

func TestReadManifestRejectsUnknownPlatform(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()
	manifest := "variables:\n  ports:\n    default: x\n    platforms: [macos]\n"
	path := filepath.Join(dir, ManifestFilename)
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	// When
	_, err := ReadManifest(dir)

	// Then
	if !errors.Is(err, ErrUnknownPlatform) || !strings.Contains(err.Error(), `"macos"`) {
		t.Fatalf("error = %v, want one naming platform macos", err)
	}
}
