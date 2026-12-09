// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/exasol/exasol-personal/internal/config"
)

type ConfigVariableType string

const (
	ConfigVariableTypeString ConfigVariableType = "string"
	ConfigVariableTypeBool   ConfigVariableType = "bool"
	ConfigVariableTypeNumber ConfigVariableType = "number"
)

// DeploymentConfigValue describes a single configurable variable as seen by
// the launcher. Name is the variable name in its preset; Flag is the name of
// its CLI flag, which carries the preset name when presets share a variable.
type DeploymentConfigValue struct {
	Name       string
	Flag       string
	Type       ConfigVariableType
	Value      any
	Default    any
	RawValue   string
	RawDefault string
}

func (v DeploymentConfigValue) DisplayName() string {
	if v.Flag != "" {
		return v.Flag
	}

	return strings.ReplaceAll(v.Name, "_", "-")
}

// PresetIdentityInfo describes the preset that owns a configuration section.
// Selector is the stable persisted identity used for comparisons (for example
// "name:aws" or "path:/abs/preset"), and is empty for a dependency.
// DisplayName and Description come from the preset manifest.
type PresetIdentityInfo struct {
	Preset      string `json:"preset"`
	Selector    string `json:"selector,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Name        string `json:"name,omitempty"`
	Path        string `json:"path,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	Description string `json:"description,omitempty"`
}

type DeploymentConfigurationSection struct {
	Identity PresetIdentityInfo
	Options  []DeploymentConfigValue
}

// DeploymentConfiguration holds one section per preset, in run order.
type DeploymentConfiguration struct {
	Presets      []DeploymentConfigurationSection
	ApplyCommand string
}

func GetDeploymentConfiguration(
	ctx context.Context,
	deployment config.DeploymentDir,
	optionNames []string,
) (DeploymentConfiguration, error) {
	var configuration DeploymentConfiguration
	err := withDeploymentSharedLock(ctx, deployment, func(deployment config.DeploymentDir) error {
		var err error
		configuration, err = readDeploymentConfiguration(deployment)
		if err != nil {
			return err
		}
		configuration, err = filterDeploymentConfiguration(configuration, optionNames)

		return err
	})
	if err != nil {
		return DeploymentConfiguration{}, err
	}

	return configuration, nil
}

// SetDeploymentConfiguration persists values keyed by variable flag name.
func SetDeploymentConfiguration(
	ctx context.Context,
	values map[string]string,
	deployment config.DeploymentDir,
) (DeploymentConfiguration, error) {
	if len(values) == 0 {
		return DeploymentConfiguration{}, errors.New("no configuration options were provided")
	}

	applyCommand := ""
	err := withDeploymentExclusiveLock(ctx, deployment,
		func(deployment config.DeploymentDir) error {
			exasolState, err := config.ReadExasolPersonalState(deployment)
			if err != nil {
				return err
			}
			composed, err := deploymentPresetsOf(deployment, exasolState)
			if err != nil {
				return err
			}
			changes, err := variablesByPreset(ComposedVariableFlags(composed), values)
			if err != nil {
				return err
			}
			if err := WorkflowStatePermitsConfigure(
				exasolState,
				exasolState.LocalRuntime,
			); err != nil {
				// Stopping is not enough to change the engine, so that refusal comes first.
				if exasolState.LocalRuntime {
					for _, variables := range changes {
						if engineErr := rejectRecordedContainerEngineChange(
							deployment, variables,
						); engineErr != nil {
							return engineErr
						}
					}
				}

				return err
			}
			applyCommand, err = configurationApplyCommand(exasolState)
			if err != nil {
				return err
			}
			if exasolState.Variables == nil {
				exasolState.Variables = map[string]map[string]string{}
			}
			for preset, variables := range changes {
				if exasolState.Variables[preset] == nil {
					exasolState.Variables[preset] = map[string]string{}
				}
				maps.Copy(exasolState.Variables[preset], variables)
			}

			return writeDeploymentVariables(ctx, deployment, exasolState)
		})
	if err != nil {
		return DeploymentConfiguration{}, err
	}

	configuration, err := GetDeploymentConfiguration(ctx, deployment, nil)
	configuration.ApplyCommand = applyCommand

	return configuration, err
}

//nolint:revive // resetAll mirrors the command-level --all flag.
func ResetDeploymentConfiguration(
	ctx context.Context,
	deployment config.DeploymentDir,
	optionNames []string,
	resetAll bool,
) (DeploymentConfiguration, error) {
	if err := validateResetSelection(optionNames, resetAll); err != nil {
		return DeploymentConfiguration{}, err
	}

	applyCommand := ""
	err := withDeploymentExclusiveLock(ctx, deployment,
		func(deployment config.DeploymentDir) error {
			var err error
			applyCommand, err = resetDeploymentConfigurationLocked(
				ctx, deployment, optionNames, resetAll,
			)

			return err
		})
	if err != nil {
		return DeploymentConfiguration{}, err
	}

	configuration, err := GetDeploymentConfiguration(ctx, deployment, nil)
	configuration.ApplyCommand = applyCommand

	return configuration, err
}

// validateResetSelection rejects the two invalid combinations of --all and
// explicit option names, before any lock is taken.
//
//nolint:revive // resetAll mirrors the command-level --all flag.
func validateResetSelection(optionNames []string, resetAll bool) error {
	if !resetAll && len(optionNames) == 0 {
		return errors.New("provide option names to reset, or pass --all")
	}
	if resetAll && len(optionNames) > 0 {
		return errors.New("pass either --all or option names, not both")
	}

	return nil
}

//nolint:revive // resetAll mirrors the command-level --all flag.
func resetDeploymentConfigurationLocked(
	ctx context.Context,
	deployment config.DeploymentDir,
	optionNames []string,
	resetAll bool,
) (string, error) {
	exasolState, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return "", err
	}
	if err := WorkflowStatePermitsConfigure(exasolState, exasolState.LocalRuntime); err != nil {
		return "", err
	}
	applyCommand, err := configurationApplyCommand(exasolState)
	if err != nil {
		return "", err
	}

	if resetAll {
		exasolState.Variables = nil
	} else {
		configuration, err := readDeploymentConfiguration(deployment)
		if err != nil {
			return "", err
		}
		if _, err := filterDeploymentConfiguration(configuration, optionNames); err != nil {
			return "", err
		}
		for _, section := range configuration.Presets {
			for _, option := range section.Options {
				if containsOption(optionNames, option) {
					delete(exasolState.Variables[section.Identity.Preset], option.Name)
				}
			}
		}
	}

	return applyCommand, writeDeploymentVariables(ctx, deployment, exasolState)
}

// writeDeploymentVariables runs the init functions on the new values before
// persisting them, so a value a preset rejects leaves the configuration
// unchanged.
func writeDeploymentVariables(
	ctx context.Context,
	deployment config.DeploymentDir,
	exasolState *config.ExasolPersonalState,
) error {
	if err := runInitFunctions(ctx, deployment, exasolState); err != nil {
		return err
	}

	return config.WriteExasolPersonalState(exasolState, deployment)
}

func configurationApplyCommand(exasolState *config.ExasolPersonalState) (string, error) {
	workflowState, err := exasolState.GetWorkflowState()
	if err != nil {
		return "", err
	}
	if _, ok := workflowState.(*config.WorkflowStateStopped); ok {
		return "start", nil
	}

	return "deploy", nil
}

func readDeploymentConfiguration(deployment config.DeploymentDir) (DeploymentConfiguration, error) {
	exasolState, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return DeploymentConfiguration{}, err
	}
	composed, err := deploymentPresetsOf(deployment, exasolState)
	if err != nil {
		return DeploymentConfiguration{}, err
	}
	flags := ComposedVariableFlags(composed)

	configuration := DeploymentConfiguration{}
	for _, preset := range composed {
		section := DeploymentConfigurationSection{
			Identity: presetIdentityInfo(
				preset.Name,
				preset.Identity,
				preset.Manifest.Name,
				preset.Manifest.Description,
			),
		}
		for _, flag := range flags {
			if flag.Preset != preset.Name {
				continue
			}
			values := exasolState.Variables[preset.Name]
			value, err := parseVariable(flag.Definition, values, flag.Variable)
			if err != nil {
				return DeploymentConfiguration{}, fmt.Errorf("preset %q: %w", preset.Name, err)
			}
			defaultValue, err := parseVariable(flag.Definition, nil, flag.Variable)
			if err != nil {
				return DeploymentConfiguration{}, fmt.Errorf("preset %q: %w", preset.Name, err)
			}
			kind, err := flag.Definition.EffectiveType()
			if err != nil {
				return DeploymentConfiguration{}, err
			}
			section.Options = append(section.Options, DeploymentConfigValue{
				Name:       flag.Variable,
				Flag:       flag.Flag,
				Type:       ConfigVariableType(kind),
				Value:      value,
				Default:    defaultValue,
				RawValue:   fmt.Sprint(value),
				RawDefault: fmt.Sprint(defaultValue),
			})
		}
		configuration.Presets = append(configuration.Presets, section)
	}

	return configuration, nil
}

func presetIdentityInfo(
	preset, selector, displayName, description string,
) PresetIdentityInfo {
	info := PresetIdentityInfo{
		Preset:      preset,
		Selector:    strings.TrimSpace(selector),
		DisplayName: strings.TrimSpace(displayName),
		Description: strings.TrimSpace(description),
	}
	kind, value, ok := strings.Cut(info.Selector, ":")
	if !ok {
		return info
	}
	info.Kind = strings.TrimSpace(kind)
	switch info.Kind {
	case "name":
		info.Name = strings.TrimSpace(value)
	case "path":
		info.Path = strings.TrimSpace(value)
	default:
		// Keep Selector/Kind for forward-compatible identity kinds.
	}

	return info
}

// filterDeploymentConfiguration keeps the selected options, which a user
// names by flag in hyphen or underscore form.
func filterDeploymentConfiguration(
	configuration DeploymentConfiguration,
	optionNames []string,
) (DeploymentConfiguration, error) {
	if len(optionNames) == 0 {
		return configuration, nil
	}

	filtered := DeploymentConfiguration{ApplyCommand: configuration.ApplyCommand}
	found := map[string]bool{}
	for _, section := range configuration.Presets {
		kept := DeploymentConfigurationSection{Identity: section.Identity}
		for _, option := range section.Options {
			if containsOption(optionNames, option) {
				kept.Options = append(kept.Options, option)
				found[normalizeConfigOptionName(option.DisplayName())] = true
			}
		}
		filtered.Presets = append(filtered.Presets, kept)
	}
	for _, optionName := range optionNames {
		if !found[normalizeConfigOptionName(optionName)] {
			return DeploymentConfiguration{}, fmt.Errorf(
				"unknown configuration option %q", optionName,
			)
		}
	}

	return filtered, nil
}

func containsOption(optionNames []string, option DeploymentConfigValue) bool {
	return slices.ContainsFunc(optionNames, func(name string) bool {
		return normalizeConfigOptionName(name) == normalizeConfigOptionName(option.DisplayName())
	})
}

// normalizeConfigOptionName converts a user-supplied option name (either
// hyphen or underscore form) into the canonical underscore form.
func normalizeConfigOptionName(name string) string {
	return strings.ReplaceAll(strings.TrimSpace(name), "-", "_")
}
