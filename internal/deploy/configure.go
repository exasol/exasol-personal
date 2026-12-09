// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"errors"
	"fmt"

	"github.com/exasol/exasol-personal/internal/config"
)

var ErrConfigureNotAllowed = errors.New("deployment cannot be configured in its current state")

// configureNotAllowedHint guides the user out of any non-initialized state in
// which the deployment may already have resources. It is used both when
// the deployment is live (running, stopped) and when a previous deploy or
// destroy was interrupted or failed: in those cases the target infrastructure may still hold
// resources whose configuration the user must not silently change.
const configureNotAllowedHint = "the deployment may already have resources;\n" +
	"run `exasol destroy` (or `exasol remove` if you have confirmed the resources are " +
	"gone) before changing configuration, then run `exasol config set` and `exasol deploy`"

const localConfigureNotAllowedHint = "the local deployment is active; " +
	"run `exasol stop` before changing its configuration"

// WorkflowStatePermitsConfigure permits initialized deployments and stopped
// local deployments. Other local and cloud states retain their lifecycle-specific
// recovery requirements.
func WorkflowStatePermitsConfigure(
	exasolState *config.ExasolPersonalState,
	localRuntime bool,
) error {
	workflowState, err := exasolState.GetWorkflowState()
	if err != nil {
		return err
	}

	if _, ok := workflowState.(*config.WorkflowStateInitialized); ok {
		return nil
	}
	if localRuntime {
		if _, ok := workflowState.(*config.WorkflowStateStopped); ok {
			return nil
		}
		switch workflowState.(type) {
		case *config.WorkflowStateRunning, *config.WorkflowStateOperationInProgress:
			return fmt.Errorf("%w: %s", ErrConfigureNotAllowed, localConfigureNotAllowedHint)
		}
	}

	return fmt.Errorf("%w: %s", ErrConfigureNotAllowed, configureNotAllowedHint)
}
