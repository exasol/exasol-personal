// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"log/slog"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/connect"
	"github.com/exasol/exasol-personal/internal/runtimeartifacts"
)

type Output struct {
	Username string `yaml:"username"`
	Hostname string `yaml:"hostname"`
	Port     int    `yaml:"port"`
	Keyfile  string `yaml:"keyfile"`
}

func WorkflowStatePermitsConnect(deployment config.DeploymentDir) error {
	// Check we are in state init or deploymentInterrupted.
	// - We are allowed to retry deployment when in the interrupted state, because
	//   tofu apply is idempotent
	exasolState, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		slog.Error("failed to read exasol personal state")
		return err
	}

	workflowState, err := exasolState.GetWorkflowState()
	if err != nil {
		slog.Error("failed to read workflow state")
		return err
	}

	if _, ok := workflowState.(*config.WorkflowStateRunning); ok {
		return nil
	}

	return newBlockedStateError(deployment, ErrUnexpectedDeploymentStatus)
}

func Connect(ctx context.Context, opts *connect.Opts, deployment config.DeploymentDir) error {
	return withConnectableDeployment(ctx, deployment,
		func(deployment config.DeploymentDir, connectionInfo *config.ConnectionInfo) error {
			return connect.Connect(ctx, opts, deployment, connectionInfo)
		})
}

// ImportParquet creates a table from a local Parquet file in a running deployment.
func ImportParquet(
	ctx context.Context,
	opts *connect.ImportOpts,
	deployment config.DeploymentDir,
) (connect.ImportResult, error) {
	var result connect.ImportResult
	err := withConnectableDeployment(ctx, deployment,
		func(deployment config.DeploymentDir, connectionInfo *config.ConnectionInfo) error {
			var err error
			result, err = connect.ImportParquet(ctx, opts, deployment, connectionInfo)

			return err
		})

	return result, err
}

func withConnectableDeployment(
	ctx context.Context,
	deployment config.DeploymentDir,
	run func(config.DeploymentDir, *config.ConnectionInfo) error,
) error {
	err := withDeploymentSharedLock(ctx, deployment,
		func(deployment config.DeploymentDir) error {
			slog.Debug("establishing connection to Exasol DB")

			if err := WorkflowStatePermitsConnect(deployment); err != nil {
				return err
			}

			connectionInfo, err := config.ResolveConnectionInfo(deployment)
			if err != nil {
				return err
			}

			if err := run(deployment, connectionInfo); err != nil {
				manager := runtimeartifacts.FromContext(ctx)

				selectedRuntime, runtimeErr := newLocalRuntime(ctx, deployment, manager)
				if runtimeErr != nil {
					return err
				}

				return diagnoseLocalFailure(ctx, selectedRuntime, err)
			}

			return nil
		})

	return err
}
