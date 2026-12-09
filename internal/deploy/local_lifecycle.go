// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"io"
	"maps"

	"github.com/exasol/exasol-personal/internal/localruntime"
	"github.com/exasol/exasol-personal/internal/presetscript"
)

// localLifecycle runs the local runtime for the `local` script module. It
// keeps sidecar failures apart from the database outcome, so the operation
// reports them without a script aborting on them.
type localLifecycle struct {
	backend            *localBackend
	out, outErr        io.Writer
	prepareOptions     localruntime.PrepareOptions
	destroyOptions     DestroyOptions
	waitTimeoutSeconds int
	sidecars           DeploymentLifecycleResult
	// preset names the preset whose script is running.
	preset string
	// onConfigure records that the deployment uses the local runtime and saves
	// the resolved settings as the preset's variables.
	onConfigure func(preset string, resolved map[string]string) error
}

var _ presetscript.Local = (*localLifecycle)(nil)

// Configure applies only the settings that changed since the last configure,
// so values the launcher resolved, such as allocated ports, stay in effect.
func (l *localLifecycle) Configure(ctx context.Context, settings map[string]string) error {
	record := l.backend.manifest
	changed := map[string]string{}
	for name, value := range settings {
		if applied, ok := record.Applied[name]; ok && applied == value {
			continue
		}
		// Zero memory leaves the size to the launcher.
		if name == localMemoryMBConfigName && value == "0" {
			continue
		}
		changed[name] = value
	}
	if record.Local == nil || len(changed) > 0 {
		if err := l.backend.Configure(ctx, changed); err != nil {
			return err
		}
	}
	resolved := maps.Clone(settings)
	if _, ok := resolved[localPortsConfigName]; ok {
		resolved[localPortsConfigName] = record.Local.Ports
	}
	record.Applied = resolved
	if err := l.backend.writeManifest(); err != nil {
		return err
	}

	return l.onConfigure(l.preset, resolved)
}

func (l *localLifecycle) Prepare(ctx context.Context, settings map[string]string) error {
	if err := l.Configure(ctx, settings); err != nil {
		return err
	}

	return l.backend.Prepare(ctx, l.out, l.outErr, l.prepareOptions)
}

func (l *localLifecycle) Deploy(ctx context.Context) error {
	return l.record(l.backend.Deploy(ctx, l.out, l.outErr, DeployOptions{}))
}

func (l *localLifecycle) Start(ctx context.Context) error {
	return l.record(l.backend.Start(ctx, l.out, l.outErr, l.waitTimeoutSeconds))
}

func (l *localLifecycle) Stop(ctx context.Context) error {
	return l.record(l.backend.Stop(ctx, l.out, l.outErr))
}

func (l *localLifecycle) Destroy(ctx context.Context) error {
	return l.backend.Destroy(ctx, l.out, l.outErr, l.destroyOptions)
}

func (l *localLifecycle) record(result DeploymentLifecycleResult) error {
	for name, err := range result.Sidecars {
		if l.sidecars.Sidecars == nil {
			l.sidecars.Sidecars = map[string]error{}
		}
		l.sidecars.Sidecars[name] = err
	}
	l.sidecars.SidecarReconciliation = errors.Join(
		l.sidecars.SidecarReconciliation, result.SidecarReconciliation,
	)

	return result.Database
}

// result combines the database outcome of a script with the sidecar failures
// of every local runtime call it made.
func (l *localLifecycle) result(database error) DeploymentLifecycleResult {
	result := l.sidecars
	result.Database = database

	return result
}
