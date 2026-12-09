// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/exasol/exasol-personal/internal/util"
)

const (
	baseURL        = "https://www.exasol.com/terms-and-conditions/"
	eulaURI        = "#h-exasol-personal-end-user-license-agreement"
	eulaURL        = baseURL + eulaURI
	EulaNoticeText = `For your reference:
By using the Exasol Personal launcher, you accept its End User License Agreement (EULA):
` + eulaURL + `

A copy of the EULA is also included as 'eula.txt' in this directory.

`
)

var (
	ErrUnknownVariable             = errors.New("unknown variable")
	ErrDeploymentDirectoryNotEmpty = errors.New("deployment directory is not empty")
	ErrDeploymentPresetMismatch    = errors.New(
		"deployment directory is initialized with different presets",
	)
)

// InitOptions bundles the preset selection, variable values, and version-check
// metadata needed to initialize a deployment directory.
type InitOptions struct {
	Presets []PresetRef
	// Variables holds raw values keyed by variable flag name.
	Variables           map[string]string
	VersionCheckEnabled bool
	CurrentVersion      string
}

// InitDeployment initializes a new deployment directory with copies of the
// composed presets, then runs their init functions.
func InitDeployment(
	ctx context.Context,
	deployment config.DeploymentDir,
	options InitOptions,
) error {
	slog.Info("validating presets")
	composed, err := ComposePresets(ctx, options.Presets)
	if err != nil {
		return err
	}
	variables, err := variablesByPreset(ComposedVariableFlags(composed), options.Variables)
	if err != nil {
		return err
	}

	// Do an initial update version check if permitted
	if options.VersionCheckEnabled {
		_, _, _ = CheckLatestVersionUpdate(ctx, options.CurrentVersion, deployment)
	}

	if err := ensureDeploymentDirReady(deployment); err != nil {
		return err
	}

	// Lock the deployment directory with exclusive access
	return withDeploymentExclusiveLock(ctx, deployment,
		func(deployment config.DeploymentDir) error {
			return initializeDeploymentLocked(ctx, deployment, options, composed, variables)
		})
}

// ensureDeploymentDirReady makes sure the deployment directory has no prior
// exasol-personal state and exists as an empty directory.
//
// Init only creates fresh deployment state. Existing deployment orchestration
// belongs to the command layer.
func ensureDeploymentDirReady(deployment config.DeploymentDir) error {
	initialized, err := config.HasExasolPersonalStateFile(deployment)
	if err != nil {
		slog.Error("failed to check deployment directory initialization")
		return err
	}
	if initialized {
		return ErrDeploymentDirectoryNotEmpty
	}

	if err := util.EnsureDir(deployment.Root()); err != nil {
		return err
	}

	return ensureDirectoryIsEmpty(deployment)
}

func initializeDeploymentLocked(
	ctx context.Context,
	deployment config.DeploymentDir,
	options InitOptions,
	composed []ComposedPreset,
	variables map[string]map[string]string,
) error {
	deploymentId, err := GenerateDeploymentId()
	if err != nil {
		return fmt.Errorf("failed to generate deployment id: %w", err)
	}
	if err := extractPresets(ctx, deployment, composed); err != nil {
		return err
	}

	slog.Debug("Initializing deployment state")
	exasolState := newInitializedState(
		options.VersionCheckEnabled,
		options.CurrentVersion,
		deploymentId,
		time.Now().UTC(),
		composed,
	)
	exasolState.Variables = variables
	if err := exasolState.SetWorkflowStateAndWrite(
		&config.WorkflowStateInitialized{},
		deployment,
	); err != nil {
		return err
	}
	if err := config.WriteDeploymentVersionMarker(deployment, options.CurrentVersion); err != nil {
		return err
	}
	if err := runInitFunctions(ctx, deployment, exasolState); err != nil {
		return err
	}

	slog.Info("successfully initialized deployment", "presets", presetNames(composed))

	return nil
}

func presetNames(composed []ComposedPreset) []string {
	names := make([]string, len(composed))
	for index, preset := range composed {
		names[index] = preset.Name
	}

	return names
}

// runInitFunctions lets presets generate files from the current variable
// values.
func runInitFunctions(
	ctx context.Context,
	deployment config.DeploymentDir,
	exasolState *config.ExasolPersonalState,
) error {
	lifecycle, err := openPresetLifecycle(ctx, deployment, exasolState)
	if err != nil {
		return err
	}

	return lifecycle.Init(ctx, nil)
}

// extractPresets writes the shared assets and a copy of every preset into the
// deployment directory.
func extractPresets(
	ctx context.Context,
	deployment config.DeploymentDir,
	composed []ComposedPreset,
) error {
	slog.Debug("writing shared files to deployment directory", "dest", ".")
	if err := presets.WriteSharedDir(ctx, deployment.Root()); err != nil {
		return fmt.Errorf("failed to write shared assets: %w", err)
	}
	for _, preset := range composed {
		slog.Debug("writing preset to deployment directory", "preset", preset.Name)
		if err := util.CopyDir(preset.Dir, deployment.PresetDir(preset.Name)); err != nil {
			return fmt.Errorf("failed to write preset %q: %w", preset.Name, err)
		}
	}

	return nil
}

func ensureDirectoryIsEmpty(deployment config.DeploymentDir) error {
	// When init is called, the deployment dir must be empty.
	slog.Debug("testing if deployment directory is empty")
	entries, err := os.ReadDir(deployment.Root())
	if err != nil {
		return err
	}

	if len(entries) != 0 {
		badFile := filepath.Join(deployment.Root(), entries[0].Name())
		slog.Error(ErrDeploymentDirectoryNotEmpty.Error(), "file", util.AbsPathNoFail(badFile))

		return fmt.Errorf("%w: file: \"%s\"", ErrDeploymentDirectoryNotEmpty, badFile)
	}

	return nil
}

//nolint:revive // versionCheckEnabled chooses persisted state shape for user configuration.
func newInitializedState(
	versionCheckEnabled bool,
	deploymentVersion string,
	deploymentId string,
	createdAt time.Time,
	composed []ComposedPreset,
) *config.ExasolPersonalState {
	lastVersionCheck := time.Date(1970, time.January, 1, 0, 0, 0, 0, time.UTC)
	if versionCheckEnabled {
		lastVersionCheck = time.Now()
	}
	selected := []string{}
	deploymentPresets := make([]config.DeploymentPreset, len(composed))
	for index, preset := range composed {
		if preset.Identity != "" {
			selected = append(selected, preset.Name)
		}
		deploymentPresets[index] = config.DeploymentPreset{
			Name:         preset.Name,
			Identity:     preset.Identity,
			Dependencies: preset.Manifest.Dependencies,
		}
	}

	return &config.ExasolPersonalState{
		DeploymentId:        deploymentId,
		ClusterIdentity:     ComputeClusterIdentity(deploymentId, selected),
		CreatedAt:           createdAt.UTC(),
		DeploymentVersion:   deploymentVersion,
		VersionCheckEnabled: versionCheckEnabled,
		LastVersionCheck:    lastVersionCheck,
		Presets:             deploymentPresets,
	}
}
