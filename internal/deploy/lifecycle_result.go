// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localinstall"
	"github.com/exasol/exasol-personal/internal/localruntime"
	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/exasol/exasol-personal/internal/resource"
)

// DeploymentLifecycleResult keeps a sidecar failure from standing in for the
// database's own condition.
type DeploymentLifecycleResult struct {
	Database error
	Sidecars map[string]error
	// What no single sidecar can be blamed for, such as an unreadable document.
	SidecarReconciliation error
}

func (result DeploymentLifecycleResult) Err() error {
	return errors.Join(
		result.Database,
		result.SidecarReconciliation,
		joinSidecarFailures(result.Sidecars),
	)
}

func joinSidecarFailures(perSidecar map[string]error) error {
	failures := make([]error, 0, len(perSidecar))
	for _, name := range slices.Sorted(maps.Keys(perSidecar)) {
		failures = append(failures, perSidecar[name])
	}

	return errors.Join(failures...)
}

// DestroyOptions carries the decisions a destroy may need from the user.
type DestroyOptions struct {
	// ConfirmWithoutContainerEngine asks whether to destroy a local deployment
	// whose container engine command is gone. Without it, such a destroy
	// fails.
	ConfirmWithoutContainerEngine func(context.Context, MissingContainerEngine) (bool, error)
}

// MissingContainerEngine names what a destroy leaves on a container engine
// whose command is gone. The deployment's service containers carry its
// container's name as a prefix.
type MissingContainerEngine struct {
	Engine    localinstall.ContainerEngine
	Container string
	Network   string
}

// newLocalRuntime selects the runtime of an existing deployment from its
// stored local settings.
func newLocalRuntime(
	ctx context.Context,
	deployment config.DeploymentDir,
) (localruntime.Runtime, error) {
	manifest, err := readLocalRecord(deployment)
	if err != nil {
		return nil, err
	}
	resolver, err := deploymentResolver(ctx, deployment)
	if err != nil {
		return nil, err
	}

	return newLocalRuntimeForPlatform(
		ctx, deployment, manifest, resolver, runtime.GOOS, runtime.GOARCH,
		localruntime.DetectContainerEngine,
	)
}

// newLocalRuntimeForPlatform takes the settings rather than reading them, so a
// backend selects its runtime from the settings it holds.
func newLocalRuntimeForPlatform(
	ctx context.Context,
	deployment config.DeploymentDir,
	manifest *localRecord,
	resolver *resource.Resolver,
	goos, goarch string,
	detect containerEngineDetector,
) (localruntime.Runtime, error) {
	switch {
	case goos == localMacOS && goarch == localMacArch:
		return localruntime.NewMacVMRuntime(deployment, resolver), nil
	case goos == localLinuxOS && (goarch == localLinuxAMD64 || goarch == localLinuxARM64):
		engine, err := localContainerEngine(ctx, deployment, manifest, goos, goarch, detect)
		if err != nil {
			return nil, err
		}

		return localruntime.NewHostLinuxRuntime(deployment, resolver, engine), nil
	case goos == localWindowsOS && goarch == localWindowsAMD64:
		engine, err := localContainerEngine(ctx, deployment, manifest, goos, goarch, detect)
		if err != nil {
			return nil, err
		}

		return localruntime.NewHostWindowsRuntime(deployment, resolver, engine), nil
	default:
		return nil, fmt.Errorf(
			"%w (current platform: %s/%s)", errUnsupportedLocalPlatform, goos, goarch,
		)
	}
}

// deploymentContext layers the resources of every preset of the deployment,
// so every command resolves the resources its deploy resolved.
func deploymentContext(
	ctx context.Context,
	deployment config.DeploymentDir,
) (context.Context, error) {
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return nil, err
	}
	for _, preset := range state.Presets {
		//nolint:fatcontext // Each preset layers its resources over the previous ones.
		ctx, err = presets.LayerContext(ctx, deployment.PresetDir(preset.Name), preset.Name)
		if err != nil {
			return nil, err
		}
	}

	return ctx, nil
}

func deploymentResolver(
	ctx context.Context,
	deployment config.DeploymentDir,
) (*resource.Resolver, error) {
	layered, err := deploymentContext(ctx, deployment)
	if err != nil {
		return nil, err
	}

	return resource.FromContext(layered), nil
}
