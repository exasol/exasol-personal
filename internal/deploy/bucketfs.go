// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"fmt"

	"github.com/exasol/exasol-personal/internal/bucketfs"
	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localruntime"
)

var (
	ErrBucketFSDeploymentStopped = errors.New(
		"the deployment is stopped; run `exasol start` first",
	)
	ErrBucketFSNoCredentials = errors.New(
		"no credentials for this bucket are stored in secrets.json; " +
			"only buckets whose credentials the launcher stored can be used",
	)
)

// WithBucket runs function with access to bucket in the deployment. Local
// deployments are accessed through their data directory, also while stopped;
// cloud deployments through the BucketFS HTTPS service of their first node.
func WithBucket(
	ctx context.Context,
	deployment config.DeploymentDir,
	bucket bucketfs.Bucket,
	confirm bucketfs.ConfirmDirectoryChange,
	function func(backend bucketfs.Backend) error,
) error {
	return withDeploymentExclusiveLock(ctx, deployment,
		func(deployment config.DeploymentDir) error {
			backend, err := openBucket(deployment, bucket, confirm)
			if err != nil {
				return err
			}

			return function(backend)
		})
}

func openBucket(
	deployment config.DeploymentDir,
	bucket bucketfs.Bucket,
	confirm bucketfs.ConfirmDirectoryChange,
) (bucketfs.Backend, error) {
	local := isLocalDeployment(deployment)
	if err := bucketFSStatePermitsAccess(deployment, local); err != nil {
		return nil, err
	}

	if local {
		return bucketfs.NewLocalBackend(localruntime.DataDir(deployment), bucket, confirm), nil
	}

	return openCloudBucket(deployment, bucket)
}

func openCloudBucket(
	deployment config.DeploymentDir,
	bucket bucketfs.Bucket,
) (bucketfs.Backend, error) {
	secrets, err := config.ReadSecrets(deployment)
	if err != nil {
		return nil, err
	}
	credentials, ok := secrets.BucketFS[bucket.Service].Buckets[bucket.Name]
	if !ok || bucket.Service != bucketfs.DefaultService {
		return nil, fmt.Errorf("bucket %s: %w", bucket, ErrBucketFSNoCredentials)
	}

	connection, err := config.ResolveConnectionInfo(deployment)
	if err != nil {
		return nil, err
	}
	if connection.Host == "" {
		return nil, errors.New("deployment connection host is missing")
	}

	return bucketfs.NewHTTPBackend(bucketfs.HTTPConfig{
		Host:   connection.Host,
		Port:   bucketfs.DefaultServicePort,
		Bucket: bucket,
		Read: bucketfs.Credential{
			Username: credentials.Read.Username,
			Password: credentials.Read.Password,
		},
		Write: bucketfs.Credential{
			Username: credentials.Write.Username,
			Password: credentials.Write.Password,
		},
		CertFingerprint:    connection.CertFingerprint,
		InsecureSkipVerify: connection.InsecureSkipCertValidation,
	})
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
