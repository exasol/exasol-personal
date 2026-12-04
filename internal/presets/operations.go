// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/util"
)

const (
	infrastructurePresetsResource = "infrastructure-presets"
	installationPresetsResource   = "installation-presets"
	sharedAssetsResource          = "shared-assets"
	resourceSpecFilename          = "resources.yaml"
)

func ResourceContext(
	ctx context.Context, kind PresetKind, preset PresetRef,
) (context.Context, string, error) {
	dir, err := presetDirectory(ctx, kind, preset)
	if err != nil {
		return nil, "", err
	}

	layered, err := LayerContext(ctx, dir, preset.Label())
	if err != nil {
		return nil, "", err
	}

	return layered, dir, nil
}

// LayerContext layers the resource specification of the preset in dir, if it
// ships one, over the resources of ctx.
func LayerContext(ctx context.Context, dir, label string) (context.Context, error) {
	raw, err := os.ReadFile(filepath.Join(dir, resourceSpecFilename))
	if errors.Is(err, os.ErrNotExist) {
		return ctx, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read resource specification for preset %q: %w", label, err)
	}

	spec, err := resource.ParseSpec(raw)
	if err != nil {
		slog.Warn("ignoring invalid preset resource specification",
			"preset", label, "error", err)

		return ctx, nil
	}
	spec = normalizePresetResourceSpec(spec, dir, label)

	return resource.NewContext(ctx, resource.FromContext(ctx).Layer(spec)), nil
}

func normalizePresetResourceSpec(
	spec resource.ResourceSpec,
	dir, preset string,
) resource.ResourceSpec {
	for resourceID, definition := range spec {
		if definition.Embed != resource.EmbedNever {
			slog.Warn("ignoring preset resource directive", "directive", "embed", "preset", preset)
			definition.Embed = resource.EmbedNever
		}
		if definition.Glob != "" {
			slog.Warn("ignoring preset resource directive", "directive", "glob", "preset", preset)
			definition.Glob = ""
		}
		for platform, artifact := range definition.Artifact {
			if (resource.FileSource{}).Handles(artifact.Locator()) {
				artifact.URL = resource.ResolveLocalLocation(dir, artifact.URL)
				definition.Artifact[platform] = artifact
			}
		}
		spec[resourceID] = definition
	}

	return spec
}

var (
	ErrUnknownInfrastructure = errors.New("the specified infrastructure preset does not exist")
	ErrUnknownInstallation   = errors.New("the specified installation preset does not exist")
)

// PresetKind identifies which preset catalog (infrastructure or
// installation) an operation applies to.
type PresetKind struct {
	resourceGroup string
	unknownErr    error
}

var (
	Infrastructure = PresetKind{infrastructurePresetsResource, ErrUnknownInfrastructure}
	Installation   = PresetKind{installationPresetsResource, ErrUnknownInstallation}
)

// WriteDir materializes preset into outDir.
func WriteDir(ctx context.Context, kind PresetKind, preset PresetRef, outDir string) error {
	dir, err := presetDirectory(ctx, kind, preset)
	if err != nil {
		return err
	}

	return util.CopyDir(dir, outDir)
}

func WriteSharedDir(ctx context.Context, outDir string) error {
	path, err := resource.FromContext(ctx).Resolve(ctx, sharedAssetsResource)
	if err != nil {
		return err
	}

	return util.CopyDir(path, outDir)
}

// ListEmbeddedPresets lists every built-in preset name of kind.
func ListEmbeddedPresets(ctx context.Context, kind PresetKind) []string {
	prefix := kind.resourceGroup + "/"
	resourceIDs := resource.FromContext(ctx).List(prefix)
	presets := make([]string, 0, len(resourceIDs))
	for _, resourceID := range resourceIDs {
		presets = append(presets, strings.TrimPrefix(resourceID, prefix))
	}

	return presets
}

// ReadInfrastructureFile reads a file from the named embedded infrastructure
// preset directory (resolved through the resource cache). relPath is
// relative to the infrastructure preset directory.
func ReadInfrastructureFile(
	ctx context.Context,
	infrastructureName, relPath string,
) ([]byte, error) {
	dir, err := presetDir(ctx, Infrastructure, infrastructureName)
	if err != nil {
		return nil, err
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	file, err := root.Open(relPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	return io.ReadAll(file)
}

func presetDir(ctx context.Context, kind PresetKind, name string) (string, error) {
	dir, err := resource.FromContext(ctx).Resolve(ctx, kind.resourceGroup+"/"+name)
	if err != nil {
		if errors.Is(err, resource.ErrUnknownMember) {
			return "", fmt.Errorf("%w: %s", kind.unknownErr, name)
		}

		return "", err
	}

	return dir, nil
}

func presetDirectory(ctx context.Context, kind PresetKind, preset PresetRef) (string, error) {
	if preset.IsPath() {
		return preset.Path, nil
	}

	return presetDir(ctx, kind, preset.Name)
}
