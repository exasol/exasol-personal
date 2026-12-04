// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"errors"
	"testing"

	"github.com/exasol/exasol-personal/internal/localruntime"
	"github.com/stretchr/testify/require"
)

func TestLocalLifecycleRecordsSidecarFailuresApartFromDatabase(t *testing.T) {
	t.Parallel()
	// Given
	operations, selected := newSidecarOperationsFixture(t)
	require.NoError(t, writeLocalDeploymentArtifacts(operations.deployment,
		&localruntime.VMRuntimeEndpoint{RuntimeEndpoint: *selected.endpoint}))
	_, err := operations.enable(t.Context(), "example", "")
	require.NoError(t, err)
	selected.containers.Fail("rm", errors.New("cleanup failed"))
	lifecycle := &localLifecycle{
		backend: newLocalBackend(operations.deployment, nil, selected),
	}
	// When
	err = lifecycle.Stop(t.Context())
	// Then
	require.NoError(t, err)
	require.Equal(t, 1, selected.stopCalls)
	result := lifecycle.result(nil)
	require.NotEmpty(t, result.Sidecars)
	require.NoError(t, result.Database)
	require.Error(t, result.Err())
}

func TestLocalLifecycleResultKeepsDatabaseOutcome(t *testing.T) {
	t.Parallel()
	// Given
	lifecycle := &localLifecycle{}
	databaseErr := errors.New("database failed")
	// When
	err := lifecycle.record(DeploymentLifecycleResult{
		Database: databaseErr,
		Sidecars: map[string]error{"example": errors.New("sidecar failed")},
	})
	// Then
	require.ErrorIs(t, err, databaseErr)
	result := lifecycle.result(err)
	require.ErrorIs(t, result.Database, databaseErr)
	require.Contains(t, result.Sidecars, "example")
}
