// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/util"
)

const (
	presetsResource      = "presets"
	sharedAssetsResource = "shared-assets"
	resourceSpecFilename = "resources.yaml"
)

func ResourceContext(
	ctx context.Context, preset PresetRef,
) (context.Context, string, error) {
	dir, err := Dir(ctx, preset)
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

var ErrUnknownPreset = errors.New("the specified preset does not exist")

// Dir returns the directory of a preset selected by name or path.
func Dir(ctx context.Context, preset PresetRef) (string, error) {
	if preset.IsPath() {
		return preset.Path, nil
	}

	dir, err := resource.FromContext(ctx).Resolve(ctx, presetsResource+"/"+preset.Name)
	if err != nil {
		if errors.Is(err, resource.ErrUnknownMember) {
			return "", fmt.Errorf("%w: %s", ErrUnknownPreset, preset.Name)
		}

		return "", err
	}

	return dir, nil
}

func WriteSharedDir(ctx context.Context, outDir string) error {
	path, err := resource.FromContext(ctx).Resolve(ctx, sharedAssetsResource)
	if err != nil {
		return err
	}

	return util.CopyDir(path, outDir)
}

// ListEmbeddedPresets returns the names of the built-in presets.
func ListEmbeddedPresets(ctx context.Context) []string {
	prefix := presetsResource + "/"
	resourceIDs := resource.FromContext(ctx).List(prefix)
	names := make([]string, 0, len(resourceIDs))
	for _, resourceID := range resourceIDs {
		names = append(names, strings.TrimPrefix(resourceID, prefix))
	}

	return names
}
