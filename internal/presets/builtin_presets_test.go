// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"path/filepath"
	"slices"
	"testing"
)

const adminUICapability = "admin-ui"

func readBuiltInManifest(t *testing.T, name string) *Manifest {
	t.Helper()

	manifest, err := ReadManifest(filepath.Join("..", "..", "assets", "presets", name))
	if err != nil {
		t.Fatalf("failed to read the %q manifest: %v", name, err)
	}

	return manifest
}

func TestBuiltInAdminUIPresetsDeclareCapability(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"aws", "azure", "exoscale"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given / When
			manifest := readBuiltInManifest(t, name)

			// Then
			if !slices.Contains(manifest.Compatibility.Provides, adminUICapability) {
				t.Fatalf("expected %q to provide %s, got %#v",
					name, adminUICapability, manifest.Compatibility.Provides)
			}
		})
	}
}

func TestBuiltInLocalPresetDoesNotDeclareAdminUICapability(t *testing.T) {
	t.Parallel()

	// Given / When
	manifest := readBuiltInManifest(t, "local")

	// Then
	if slices.Contains(manifest.Compatibility.Provides, adminUICapability) {
		t.Fatalf("expected local not to provide %s, got %#v",
			adminUICapability, manifest.Compatibility.Provides)
	}
}
