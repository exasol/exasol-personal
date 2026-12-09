// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"fmt"
	"log/slog"
	slashpath "path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/resource"
)

// presetIdentityOf returns a stable selector for a preset reference, suitable
// for persisting in launcher state and for equality comparisons.
//
// Format: "name:<embedded-preset-name>", "path:<absolute-path>[@ref][#subpath]",
// or "uri:<url>[@ref][#subpath]".
func presetIdentityOf(preset PresetRef) string {
	if preset.Identity != "" {
		return preset.Identity
	}
	if preset.IsPath() {
		path := filepath.Clean(strings.TrimSpace(preset.Path))
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}

		return "path:" + path
	}

	return "name:" + strings.TrimSpace(preset.Name)
}

// A local directory is used in place, so its resolved path is its location.
func sourceIdentity(descriptor resource.Descriptor, resolvedPath string) string {
	loc := descriptor.Locator
	local := (resource.FileSource{}).Handles(loc)
	if local && loc.Ref == "" && !descriptor.Extract {
		return "path:" + resolvedPath
	}

	identity := "uri:" + loc.String()
	if local {
		location := resource.Locator{URL: canonicalLocalPath(loc.URL), Ref: loc.Ref}
		identity = "path:" + location.String()
	}
	if descriptor.Subpath != "" {
		identity += "#" + slashpath.Clean(descriptor.Subpath)
	}

	return identity
}

func canonicalLocalPath(location string) string {
	localPath, err := filepath.Abs(strings.TrimPrefix(location, resource.FileURLScheme))
	if err != nil {
		return location
	}
	if resolved, err := filepath.EvalSymlinks(localPath); err == nil {
		return resolved
	}

	return localPath
}

// presetIdentityDisplay strips the kind prefix from a stored identity for
// human-readable error messages.
func presetIdentityDisplay(identity string) string {
	for _, prefix := range []string{"name:", "path:", "uri:"} {
		if rest, ok := strings.CutPrefix(identity, prefix); ok {
			return rest
		}
	}

	return identity
}

// EnsureDeploymentPresetIdentityMatches verifies the requested presets, with
// the defaults a single preset adds, match the presets the deployment
// directory was initialized with.
func EnsureDeploymentPresetIdentityMatches(
	ctx context.Context,
	deployment config.DeploymentDir,
	requested []PresetRef,
) error {
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return err
	}
	composed, err := ComposePresets(ctx, requested)
	if err != nil {
		return err
	}
	var requestedIdentities []string
	for _, preset := range composed {
		if preset.Identity != "" {
			requestedIdentities = append(requestedIdentities, preset.Identity)
		}
	}
	existing := selectedPresetIdentities(state)
	if slices.Equal(existing, requestedIdentities) {
		slog.Info("deployment directory is already initialized with the requested presets")

		return nil
	}

	return fmt.Errorf(
		"%w: existing presets %s; requested presets %s.\n"+
			"Run `exasol destroy --remove` before initializing different presets, "+
			"or run `exasol remove` if the deployment resources are already gone",
		ErrDeploymentPresetMismatch,
		displayIdentities(existing),
		displayIdentities(requestedIdentities),
	)
}

func selectedPresetIdentities(state *config.ExasolPersonalState) []string {
	var identities []string
	for _, preset := range state.Presets {
		if preset.Identity != "" {
			identities = append(identities, preset.Identity)
		}
	}

	return identities
}

func displayIdentities(identities []string) string {
	quoted := make([]string, len(identities))
	for index, identity := range identities {
		quoted[index] = strconv.Quote(presetIdentityDisplay(identity))
	}

	return strings.Join(quoted, ", ")
}

// ResolveDeploymentPresetIdentity returns the display-ready names of the
// selected presets of an initialized deployment, in run order.
func ResolveDeploymentPresetIdentity(deployment config.DeploymentDir) ([]string, error) {
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return nil, err
	}
	identities := selectedPresetIdentities(state)
	names := make([]string, len(identities))
	for index, identity := range identities {
		names[index] = presetIdentityDisplay(identity)
	}

	return names, nil
}
