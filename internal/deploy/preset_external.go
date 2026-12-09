// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/exasol/exasol-personal/internal/resource"
)

// ResolvePreset resolves an external preset URI to a local directory path and
// verifies that it holds a preset manifest.
func ResolvePreset(
	ctx context.Context,
	resolver *resource.Resolver,
	uri string,
) (PresetRef, error) {
	descriptor := resource.ParseURI(uri)

	descriptor.Extract = needsExtraction(descriptor.Locator.URL)
	resolvedPath, err := resolver.ResolveDescriptor(ctx, descriptor)
	if err != nil {
		return PresetRef{}, fmt.Errorf("resolving preset %q: %w", uri, err)
	}
	ref := PresetRef{Path: resolvedPath, Identity: sourceIdentity(descriptor, resolvedPath)}

	return ref, verifyPresetManifest(resolvedPath, uri)
}

func needsExtraction(url string) bool {
	return strings.HasSuffix(url, ".tar.gz") ||
		strings.HasSuffix(url, ".tgz") ||
		strings.HasSuffix(url, ".zip")
}

func verifyPresetManifest(resolvedPath, uri string) error {
	manifestPath := filepath.Join(resolvedPath, presets.ManifestFilename)
	if _, err := os.Stat(manifestPath); err != nil {
		return fmt.Errorf(
			"preset %q resolved to %q but does not contain a preset manifest (%s)",
			uri, resolvedPath, presets.ManifestFilename,
		)
	}

	return nil
}
