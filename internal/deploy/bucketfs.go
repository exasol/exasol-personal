// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"

	"github.com/exasol/exasol-personal/internal/bucketfs"
	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localruntime"
)

var (
	ErrBucketFSDeploymentStopped = errors.New(
		"the deployment is stopped; run `exasol start` first",
	)
	ErrBucketFSNotSupported = errors.New(
		"BucketFS file access is not supported for this deployment",
	)
)

// WithBucket runs function with access to bucket in the deployment. Local
// deployments are accessed through their data directory, also while stopped.
func WithBucket(
	ctx context.Context,
	deployment config.DeploymentDir,
	bucket bucketfs.Bucket,
	function func(backend bucketfs.Backend) error,
) error {
	return withDeploymentSharedLock(ctx, deployment,
		func(deployment config.DeploymentDir) error {
			backend, err := openBucket(deployment, bucket)
			if err != nil {
				return err
			}

			return function(backend)
		})
}

func openBucket(deployment config.DeploymentDir, bucket bucketfs.Bucket) (bucketfs.Backend, error) {
	local := isLocalDeployment(deployment)
	if err := bucketFSStatePermitsAccess(deployment, local); err != nil {
		return nil, err
	}

	if local {
		return bucketfs.NewLocalBackend(localruntime.DataDir(deployment), bucket), nil
	}

	return nil, ErrBucketFSNotSupported
}

func bucketFSStatePermitsAccess(deployment config.DeploymentDir, local bool) error {
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return err
	}
	workflowState, err := state.GetWorkflowState()
	if err != nil {
		return err
	}

	switch workflowState.(type) {
	case *config.WorkflowStateRunning:
		return nil
	case *config.WorkflowStateStopped:
		if local {
			return nil
		}

		return ErrBucketFSDeploymentStopped
	case *config.WorkflowStateInitialized:
		return ErrDeploymentNotPresent
	default:
		return newBlockedStateError(deployment, ErrUnexpectedDeploymentStatus)
	}
}
