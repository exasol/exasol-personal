// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localinstall"
	"github.com/exasol/exasol-personal/internal/localruntime"
)

const localDatabaseOutputLines = 5

// LocalDatabaseNotReadyError reports a local database whose container started
// but that never accepted a connection.
type LocalDatabaseNotReadyError struct {
	Report localinstall.ContainerReport
	Cause  error
}

func (err *LocalDatabaseNotReadyError) Error() string {
	message := err.summary()
	if output := lastLines(err.Report.Output, localDatabaseOutputLines); output != "" {
		message += "\nLast database output:\n  " + strings.ReplaceAll(output, "\n", "\n  ")
	}

	return message + "\nLast connection attempt: " + err.Cause.Error()
}

func (err *LocalDatabaseNotReadyError) Unwrap() error { return err.Cause }

func (err *LocalDatabaseNotReadyError) summary() string {
	switch {
	case err.Report.Restarts > 0:
		return fmt.Sprintf(
			"the database did not start: its container keeps exiting (restarted %d times)",
			err.Report.Restarts,
		)
	case !err.Report.Running:
		return fmt.Sprintf(
			"the database did not start: its container exited with code %d", err.Report.ExitCode,
		)
	default:
		return "the database did not accept connections in time"
	}
}

// explainLocalDatabaseNotReady must run before the runtime is stopped, which
// removes the container and its output. A crashed container is reported ahead of
// any reachability guess, because it serves no port either.
func explainLocalDatabaseNotReady(
	ctx context.Context,
	runtime localruntime.Runtime,
	cause error,
) error {
	report, err := runtime.DatabaseReport(ctx)
	if err != nil {
		slog.Debug("could not inspect the database container", "error", err)

		return diagnoseLocalFailure(ctx, runtime, cause)
	}
	slog.Debug("database container did not become ready",
		"running", report.Running, "exitCode", report.ExitCode,
		"restarts", report.Restarts, "output", report.Output)
	if !report.Crashed() {
		if diagnosed := diagnoseLocalFailure(ctx, runtime, cause); errors.Is(
			diagnosed, ErrLocalReachability,
		) {
			return diagnosed
		}
	}

	return &LocalDatabaseNotReadyError{Report: *report, Cause: cause}
}

func lastLines(text string, count int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")

	return strings.Join(lines[max(0, len(lines)-count):], "\n")
}

// LocalRuntimeLeftRunningError reports a failure on a local runtime that an
// earlier command had started and that was therefore left as it is.
type LocalRuntimeLeftRunningError struct {
	// RetryCommand is the command to run once `exasol stop` has finished.
	RetryCommand string
	Cause        error
}

func (err *LocalRuntimeLeftRunningError) Error() string { return err.Cause.Error() }

func (err *LocalRuntimeLeftRunningError) Unwrap() error { return err.Cause }

// explainLeftoverVM adds the retry command to a start refused because of a
// leftover VM. Stopping keeps an unfinished deployment unfinished.
func explainLeftoverVM(err error, exasolState *config.ExasolPersonalState) error {
	if _, leftover := errors.AsType[*localruntime.LeftoverVMError](err); !leftover {
		return err
	}
	retry := config.StartOperation
	workflowState, stateErr := exasolState.GetWorkflowState()
	if stateErr == nil && deploymentUnfinished(workflowState) {
		retry = config.DeployOperation
	}

	return &LocalRuntimeLeftRunningError{RetryCommand: retry, Cause: err}
}

func deploymentUnfinished(workflowState any) bool {
	switch state := workflowState.(type) {
	case *config.WorkflowStateInitialized, *config.WorkflowStateDeploymentFailed:
		return true
	case *config.WorkflowStateInterrupted:
		return state.InterruptedDuringOperation == config.DeployOperation
	case *config.WorkflowStateOperationInProgress:
		return state.Operation == config.DeployOperation
	default:
		return false
	}
}
