// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"

	"github.com/exasol/exasol-personal/internal/config"
)

var ErrNoNodesFound = errors.New("no nodes found in the active deployment")

func OpenHostShell(
	ctx context.Context,
	deployment config.DeploymentDir,
	selectedNode string,
	command []string,
) error {
	return withDeploymentSharedLock(ctx, deployment, func(deployment config.DeploymentDir) error {
		lifecycle, err := openDeploymentLifecycle(ctx, deployment)
		if err != nil {
			return err
		}

		return lifecycle.OpenHostShell(ctx, selectedNode, command)
	})
}

func OpenCOSShell(ctx context.Context, deployment config.DeploymentDir) error {
	return withDeploymentSharedLock(ctx, deployment, func(deployment config.DeploymentDir) error {
		lifecycle, err := openDeploymentLifecycle(ctx, deployment)
		if err != nil {
			return err
		}

		return lifecycle.OpenCOSShell(ctx)
	})
}
