// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"os"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/sidecar"
	"github.com/stretchr/testify/require"
)

const invalidSidecarFile = "container:\n  image: caddy:2\n  restartPolicy: Sometimes\n"

func writeInvalidSidecar(t *testing.T, deployment config.DeploymentDir, name string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(deployment.SidecarsPath(), 0o700))
	require.NoError(t, os.WriteFile(
		deployment.SidecarPath(name), []byte(invalidSidecarFile), 0o600,
	))
}

func TestSidecarInvalidFileFailsOperationsOnItsName(t *testing.T) {
	t.Parallel()
	for name, operation := range map[string]func(*deploymentSidecars) error{
		"enable": func(sidecars *deploymentSidecars) error {
			_, err := sidecars.enable(t.Context(), "broken", "")
			return err
		},
		"disable": func(sidecars *deploymentSidecars) error {
			_, err := sidecars.disable(t.Context(), "broken", false)
			return err
		},
		"status": func(sidecars *deploymentSidecars) error {
			return sidecars.knownName("broken")
		},
		"config": func(sidecars *deploymentSidecars) error {
			_, err := sidecars.configurePorts(t.Context(), "broken", "")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Given
			operations, _ := newSidecarOperationsFixture(t)
			writeInvalidSidecar(t, operations.deployment, "broken")
			// When
			err := operation(operations)
			// Then
			require.ErrorContains(t, err, "sidecars/broken.yaml: container.restartPolicy")
			require.FileExists(t, operations.deployment.SidecarPath("broken"))
		})
	}
}

func TestSidecarEnableKeepsTheRecordedFailureOfAnInvalidFile(t *testing.T) {
	t.Parallel()
	// Given
	operations, _ := newSidecarOperationsFixture(t)
	writeInvalidSidecar(t, operations.deployment, "broken")
	// When
	_, err := operations.enable(t.Context(), "example", "")
	// Then
	require.NoError(t, err)
	recorded, err := config.ReadSidecarState(operations.deployment)
	require.NoError(t, err)
	require.Contains(t, recorded["broken"], "sidecars/broken.yaml")
}

func TestSidecarReconciliationKeepsTheContainerOfAnInvalidFile(t *testing.T) {
	t.Parallel()
	// Given
	operations, selected := newSidecarOperationsFixture(t)
	_, err := operations.enable(t.Context(), "example", "")
	require.NoError(t, err)
	writeInvalidSidecar(t, operations.deployment, "example")
	container := selected.exampleContainer()
	selected.forwarding = true
	forward := sidecar.PublishedPort{Sidecar: "example", HostPort: 18080, RuntimePort: 28080}
	selected.publishedPorts = []sidecar.PublishedPort{forward}
	// When
	failures, err := operations.reconcile(t.Context(), false)
	// Then
	require.NoError(t, err)
	require.ErrorContains(t, failures["example"], "sidecars/example.yaml")
	require.Same(t, container, selected.exampleContainer())
	require.Equal(t, []sidecar.PublishedPort{forward}, selected.publishedPorts)
	recorded, err := config.ReadSidecarState(operations.deployment)
	require.NoError(t, err)
	require.Contains(t, recorded["example"], "sidecars/example.yaml")
}
