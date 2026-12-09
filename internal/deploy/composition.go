// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/presets"
)

// ComposedPreset is one preset of a deployment in run order. Identity is empty
// for a dependency, which its dependent selects.
type ComposedPreset struct {
	presets.Member

	Identity string
}

// ComposePresets resolves the selected presets, completes a single preset
// with its defaults, inserts dependencies and checks that the requirements of
// every preset are met.
func ComposePresets(ctx context.Context, selected []PresetRef) ([]ComposedPreset, error) {
	if len(selected) == 0 {
		return nil, errors.New("select at least one preset")
	}
	identities := map[string]string{}
	members := make([]presets.Member, 0, len(selected))
	for _, ref := range selected {
		member, identity, err := selectPreset(ctx, ref)
		if err != nil {
			return nil, err
		}
		identities[member.Name] = identity
		members = append(members, member)
	}
	members, err := presets.WithDefaults(members, func(name string) (presets.Member, error) {
		member, identity, err := selectPreset(ctx, PresetRef{Name: name})
		if err != nil {
			return presets.Member{}, err
		}
		identities[member.Name] = identity

		return member, nil
	})
	if err != nil {
		return nil, err
	}
	members, err = presets.ExpandDependencies(ctx, members)
	if err != nil {
		return nil, err
	}
	if err := presets.CheckCompatibility(members); err != nil {
		return nil, err
	}

	composed := make([]ComposedPreset, len(members))
	for index, member := range members {
		composed[index] = ComposedPreset{Member: member, Identity: identities[member.Name]}
	}

	return composed, nil
}

func selectPreset(ctx context.Context, ref PresetRef) (presets.Member, string, error) {
	identity := presetIdentityOf(ref)
	name := ref.Name
	if ref.IsPath() {
		if err := validatePresetDir(ref.Path); err != nil {
			return presets.Member{}, "", err
		}
		var err error
		name, err = presets.NameFromLocation(presetIdentityDisplay(identity))
		if err != nil {
			return presets.Member{}, "", err
		}
	} else if known := presets.ListEmbeddedPresets(ctx); !slices.Contains(known, name) {
		return presets.Member{}, "", fmt.Errorf(
			"unknown preset %q; available: %s", name, strings.Join(known, ", "),
		)
	}
	dir, err := presets.Dir(ctx, ref)
	if err != nil {
		return presets.Member{}, "", err
	}
	manifest, err := presets.ReadManifest(dir)
	if err != nil {
		return presets.Member{}, "", fmt.Errorf("failed to load preset %q: %w", ref.Label(), err)
	}

	return presets.Member{Name: name, Dir: dir, Manifest: manifest}, identity, nil
}

func validatePresetDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("preset path %q does not exist", dir)
		}

		return fmt.Errorf("failed to access preset path %q: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("preset path %q is not a directory", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, presets.ManifestFilename)); err != nil {
		return fmt.Errorf(
			"preset path %q is missing required file %q", dir, presets.ManifestFilename,
		)
	}

	return nil
}

// ComposedVariableFlags names the flag of every variable of the presets on
// this host.
func ComposedVariableFlags(composed []ComposedPreset) []presets.VariableFlag {
	members := make([]presets.Member, len(composed))
	for index, preset := range composed {
		members[index] = preset.Member
	}

	return presets.VariableFlags(members, runtime.GOOS)
}

// DeploymentPresets returns the presets of an initialized deployment from its
// copies in the deployment directory.
func DeploymentPresets(deployment config.DeploymentDir) ([]ComposedPreset, error) {
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return nil, err
	}

	return deploymentPresetsOf(deployment, state)
}

func deploymentPresetsOf(
	deployment config.DeploymentDir, state *config.ExasolPersonalState,
) ([]ComposedPreset, error) {
	composed := make([]ComposedPreset, 0, len(state.Presets))
	for _, preset := range state.Presets {
		dir := deployment.PresetDir(preset.Name)
		manifest, err := presets.ReadManifest(dir)
		if err != nil {
			return nil, err
		}
		composed = append(composed, ComposedPreset{
			Name:     preset.Name,
			Dir:      dir,
			Manifest: manifest,
			Identity: preset.Identity,
		})
	}

	return composed, nil
}

// variablesByPreset maps flag values to the variables they set, keyed by
// preset then variable, and checks each value against its type.
func variablesByPreset(
	flags []presets.VariableFlag, values map[string]string,
) (map[string]map[string]string, error) {
	byFlag := map[string]presets.VariableFlag{}
	for _, flag := range flags {
		byFlag[flag.Flag] = flag
	}
	result := map[string]map[string]string{}
	for name, raw := range values {
		flag, ok := byFlag[strings.ReplaceAll(name, "_", "-")]
		if !ok {
			return nil, fmt.Errorf("%w %q", ErrUnknownVariable, name)
		}
		if _, err := parseVariable(
			flag.Definition, map[string]string{flag.Variable: raw}, flag.Variable,
		); err != nil {
			return nil, err
		}
		if result[flag.Preset] == nil {
			result[flag.Preset] = map[string]string{}
		}
		result[flag.Preset][flag.Variable] = raw
	}

	return result, nil
}
