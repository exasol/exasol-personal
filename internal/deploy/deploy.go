// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localinstall"
	"github.com/exasol/exasol-personal/internal/localports"
	"github.com/exasol/exasol-personal/internal/util"
)

const (
	cloudDeployFailureResourceHint = "Deployment may have created cloud resources " +
		"that can incur costs. " +
		"Fix the problem and run `deploy` again, or run `destroy` to clean up."
	localDeployFailureResourceHint = "Deployment may have created local runtime files and " +
		"containers. Fix the problem and run `deploy` again, or run `destroy` to clean up."
)

func appendDeployFailureHint(
	deployment config.DeploymentDir,
	err error,
) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf(
		"%w\n\nInspect launcher logs at %s for details. %s%s",
		err,
		deployment.Resolve("deployment.log"),
		deployFailureResourceHint(deployment),
		deployFailureResourceHintSuffix(deployment),
	)
}

func deployFailureResourceHint(deployment config.DeploymentDir) string {
	state, err := config.ReadExasolPersonalState(deployment)
	if err == nil && state.LocalRuntime {
		return localDeployFailureResourceHint
	}

	return cloudDeployFailureResourceHint
}

func deployFailureResourceHintSuffix(deployment config.DeploymentDir) string {
	if _, statErr := os.Stat(deployment.NodeDetailsPath()); statErr == nil {
		return fmt.Sprintf(
			" Additional deployment diagnostics are stored in %s.",
			deployment.NodeDetailsPath(),
		)
	}

	return ""
}

//nolint:revive
func Deploy(
	ctx context.Context,
	deployment config.DeploymentDir,
	verbose bool,
	options DeployOptions,
) error {
	slog.Debug("Running deploy")

	return withDeploymentExclusiveLock(ctx, deployment,
		func(deployment config.DeploymentDir) error {
			return deployLocked(ctx, deployment, verbose, options)
		})
}

func WorkflowStatePermitsDeploy(
	exasolState *config.ExasolPersonalState,
	deployment config.DeploymentDir,
) error {
	// Check we are in state init, inprogress or deploymentInterrupted.
	// - We are allowed to retry deployment when in the interrupted state, because
	//   tofu apply is idempotent
	workflowState, err := exasolState.GetWorkflowState()
	if err != nil {
		slog.Error("failed to read workflow state")
		return err
	}

	switch state := workflowState.(type) {
	case *config.WorkflowStateInitialized,
		*config.WorkflowStateDeploymentFailed,
		*config.WorkflowStateRunning:
		return nil

	case *config.WorkflowStateOperationInProgress:
		if state.Operation == config.DeployOperation {
			return nil
		}

		return newBlockedStateError(deployment, ErrUnspportedOperation)

	case *config.WorkflowStateInterrupted:
		if state.InterruptedDuringOperation == config.DeployOperation {
			slog.Debug("deploying in workflow state `deploymentInterrupted`")
			return nil
		}
	default:
	}

	return newBlockedStateError(deployment, ErrUnexpectedDeploymentStatus)
}

//nolint:revive // verbose mirrors the command-level --verbose flag.
func deployLocked(
	ctx context.Context,
	deployment config.DeploymentDir,
	verbose bool,
	options DeployOptions,
) error {
	exasolState, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		slog.Error("failed to read exasol personal state")
		return err
	}

	if err := WorkflowStatePermitsDeploy(exasolState, deployment); err != nil {
		return err
	}
	lifecycle, err := openPresetLifecycle(ctx, deployment, exasolState)
	if err != nil {
		return err
	}
	var externalCommandOutput io.Writer
	if verbose {
		externalCommandOutput = os.Stderr
	}
	// Prepare before recording an operation in progress: a declined or
	// failed prerequisite must leave the deployment retryable rather than
	// stranded mid-operation.
	if err := lifecycle.Prepare(
		ctx,
		externalCommandOutput,
		externalCommandOutput,
		options.RuntimePreparation,
	); err != nil {
		return err
	}

	if err := exasolState.SetWorkflowStateAndWrite(&config.WorkflowStateOperationInProgress{
		Operation: config.DeployOperation,
	}, deployment); err != nil {
		slog.Error("failed to set workflow state to in-progress", "error", err.Error())
	}

	return runDeployLifecycle(
		ctx,
		exasolState,
		deployment,
		lifecycle,
		externalCommandOutput,
		options,
	)
}

// runDeployLifecycle keeps the interruption signal handler registered only
// while the preset scripts run.
//
//nolint:revive // verbose mirrors the command-level --verbose flag.
func runDeployLifecycle(
	ctx context.Context,
	exasolState *config.ExasolPersonalState,
	deployment config.DeploymentDir,
	presetLifecycle *presetLifecycle,
	externalCommandOutput io.Writer,
	options DeployOptions,
) error {
	// Register signal handler for catching interruptions and set state
	// in case of interruption
	unregister, _ := util.RegisterOnceSignalHandler(func() {
		slog.Warn("Deployment interrupted")
		if err := exasolState.SetWorkflowStateAndWrite(&config.WorkflowStateInterrupted{
			Error:                      "Deployment interrupted via signal",
			InterruptedDuringOperation: config.DeployOperation,
		}, deployment); err != nil {
			slog.Error("failed to set workflow state to in-progress", "error", err.Error())
		}
	})
	defer unregister()

	lifecycle := presetLifecycle.Deploy(
		ctx,
		externalCommandOutput,
		externalCommandOutput,
		options,
	)
	if err := lifecycle.Database; err != nil {
		unregister()
		_, unavailable := localports.AsUnavailable(err)
		if unavailable {
			return restoreStateAfterUnavailableLocalPort(
				exasolState,
				deployment,
				&config.WorkflowStateInitialized{},
				err,
			)
		}

		return recordDeployFailure(exasolState, deployment, err)
	}

	// Stop handling interrupts before committing success state
	unregister()

	// Only the database decides whether the deployment succeeded, so a sidecar
	// failure is reported without failing a database that is up.
	for name, failure := range lifecycle.Sidecars {
		slog.Warn("sidecar did not start", "sidecar", name, "error", failure)
	}
	if lifecycle.SidecarReconciliation != nil {
		slog.Warn("sidecar reconciliation failed", "error", lifecycle.SidecarReconciliation)
	}

	return finalizeSuccessfulDeploy(ctx, exasolState, deployment)
}

// recordDeployFailure appends diagnostic hints to err and persists the
// deployment-failed workflow state before returning the enriched error.
func recordDeployFailure(
	exasolState *config.ExasolPersonalState,
	deployment config.DeploymentDir,
	err error,
) error {
	slog.Debug("deployment failed", "error", err.Error())
	logRuntimeOutput(err)
	deployErr := appendDeployFailureHint(deployment, err)
	if stateErr := exasolState.SetWorkflowStateAndWrite(
		&config.WorkflowStateDeploymentFailed{
			Error: deployErr.Error(),
		},
		deployment,
	); stateErr != nil {
		slog.Warn("failed to persist deployment failure state", "error", stateErr)
	}

	return deployErr
}

func logRuntimeOutput(err error) {
	if stderr := localinstall.CommandStderr(err); stderr != "" {
		slog.Debug("container runtime command output", "stderr", stderr)
	}
}

// finalizeSuccessfulDeploy commits the running workflow state and writes the
// connection instructions after a successful deploy and installation phase.
func finalizeSuccessfulDeploy(
	ctx context.Context,
	exasolState *config.ExasolPersonalState,
	deployment config.DeploymentDir,
) error {
	if err := exasolState.SetWorkflowStateAndWrite(
		&config.WorkflowStateRunning{},
		deployment,
	); err != nil {
		slog.Error("failed to write workflow state")
		return err
	}

	reconcileCustomSLCsAfterStart(ctx, deployment)

	connectionInstructions, err := getConnectionInstructionsTextUnsafe(ctx, deployment)
	if err != nil {
		slog.Error("failed to collect connection instructions")
		return err
	}
	if err := writeConnectionInstructionsFile(deployment, connectionInstructions); err != nil {
		slog.Error("failed to write connection instructions")
		return err
	}

	slog.Info("Completed deploying")

	return nil
}
