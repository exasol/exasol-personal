// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"

	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/sidecar"
)

// localRetryGuidance is offered whenever a local lifecycle operation fails and
// leaves a deployment that can be retried, on every platform and whether or not
// the launcher identified the cause. It names the port commands without
// claiming a port caused the failure, because an unavailable port is both the
// most common fixable cause and the one the launcher cannot always recognize.
const localRetryGuidance = "The deployment is stopped, so you can fix the reported problem " +
	"and retry:\n" +
	"  exasol start\n" +
	"If the database could not claim its configured port, select another one first:\n" +
	"  exasol config set --ports db:<available-port>\n" +
	"  exasol config set --ports auto"

// localDatabaseRetryGuidance leaves out the port commands, because a database
// whose container started had already claimed its port.
const localDatabaseRetryGuidance = "The deployment is stopped, so you can fix the reported " +
	"problem and retry:\n" +
	"  exasol start%s\n" +
	"More of the database output is in deployment.log in the deployment directory."

func addDeploymentRecoveryCallToAction(err error) {
	addDeploymentRecoveryCallToActionFor(err, commonFlags.Selection())
}

func addDeploymentRecoveryCallToActionFor(err error, selection string) {
	if errors.Is(err, deploy.ErrSidecarRestartRequired) {
		addTerminalCallToAction(sidecarRestartGuidance)
	}

	if unsupported, ok := errors.AsType[*deploy.SidecarNetworkUnsupportedError](err); ok {
		guidance := sidecarKernelGuidance
		if unsupported.WSL {
			guidance = sidecarWSLUpdateGuidance
		}
		addTerminalCallToAction(fmt.Sprintf(guidance, selection))
	}

	if conflict, ok := errors.AsType[*sidecar.PortConflictError](err); ok {
		addTerminalCallToAction(fmt.Sprintf(
			"Select another host port for sidecar %s:\n"+
				"  exasol sidecar config set %s --ports %s:<available-port>%s\n"+
				"  exasol sidecar config reset %s ports%s",
			conflict.Sidecar,
			conflict.Sidecar, conflict.Port, selection,
			conflict.Sidecar, selection,
		))
	} else if startup, ok := errors.AsType[*sidecar.StartupError](err); ok {
		addTerminalCallToAction(fmt.Sprintf(
			"Inspect the reported sidecar for the full diagnosis:\n"+
				"  exasol sidecar status %s%s",
			startup.Sidecar, selection,
		))
	}

	if recovery, ok := errors.AsType[*deploy.LocalPortRecoveryError](err); ok {
		addTerminalCallToAction(fmt.Sprintf(
			"Select a replacement port for local service %q, then retry:\n"+
				"  exasol config set --ports %s:<available-port>\n"+
				"  exasol config set --ports auto",
			recovery.Service,
			recovery.Service,
		))

		return
	}

	if left, ok := errors.AsType[*deploy.LocalRuntimeLeftRunningError](err); ok {
		addTerminalCallToAction(fmt.Sprintf(
			"An earlier command started the local runtime, so it was left running. "+
				"Stop it, then retry:\n"+
				"  exasol stop%s\n"+
				"  exasol %s%s",
			selection, left.RetryCommand, selection,
		))

		return
	}

	if _, ok := errors.AsType[*deploy.LocalRetryableFailureError](err); ok {
		if _, notReady := errors.AsType[*deploy.LocalDatabaseNotReadyError](err); notReady {
			addTerminalCallToAction(fmt.Sprintf(localDatabaseRetryGuidance, selection))

			return
		}
		addTerminalCallToAction(localRetryGuidance)
	}
}
