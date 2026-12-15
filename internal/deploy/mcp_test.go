// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/stretchr/testify/require"
)

const mcpTestDefinition = `container:
  image: example.org/mcp:1
  ports:
    - name: mcp
      containerPort: 4896
      hostPort: 14896
endpoints:
  - port: mcp
    scheme: http
    path: /mcp
`

func TestMCPServerURLUsesTheSavedDefinition(t *testing.T) {
	t.Parallel()
	// Given
	deployment := initLocalDeploymentForInfoTest(t)
	writeSidecarForInfoTest(t, deployment, MCPSidecarName, mcpTestDefinition)
	// When
	endpoint, err := MCPServerURL(deployment)
	// Then
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:14896/mcp", endpoint)
}

func TestMCPServerURLRequiresAnEnabledServer(t *testing.T) {
	t.Parallel()
	for name, definition := range map[string]string{
		"missing":  "",
		"disabled": "enabled: false\n" + mcpTestDefinition,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Given
			deployment := initLocalDeploymentForInfoTest(t)
			if definition != "" {
				writeSidecarForInfoTest(t, deployment, MCPSidecarName, definition)
			}
			// When
			_, err := MCPServerURL(deployment)
			// Then
			require.ErrorIs(t, err, ErrMCPServerNotEnabled)
		})
	}
}

func TestMCPServerURLReportsAnInvalidDefinition(t *testing.T) {
	t.Parallel()
	// Given
	deployment := initLocalDeploymentForInfoTest(t)
	writeSidecarForInfoTest(t, deployment, MCPSidecarName, "container: {}\n")
	// When
	_, err := MCPServerURL(deployment)
	// Then
	require.ErrorContains(t, err, "sidecars/mcp.yaml")
	require.False(t, SuggestMCPServer(deployment))
}

func TestMCPServerURLRequiresAPublishedEndpoint(t *testing.T) {
	t.Parallel()
	// Given
	deployment := initLocalDeploymentForInfoTest(t)
	writeSidecarForInfoTest(t, deployment, MCPSidecarName,
		"container:\n  image: example.org/mcp:1\n")
	// When
	_, err := MCPServerURL(deployment)
	// Then
	require.ErrorIs(t, err, ErrMCPServerNoEndpoint)
}

func TestMCPServerURLRejectsDeploymentsWithoutSidecarSupport(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	initDeploymentForInfoTest(t, deployment)
	// When
	_, err := MCPServerURL(deployment)
	// Then
	require.ErrorIs(t, err, ErrSidecarsUnsupported)
}

func TestSuggestMCPServerUntilItIsEnabled(t *testing.T) {
	t.Parallel()
	// Given
	deployment := initLocalDeploymentForInfoTest(t)
	cloud := config.NewDeploymentDir(t.TempDir())
	initDeploymentForInfoTest(t, cloud)
	// When / Then
	require.Equal(t, CatalogSupports(MCPSidecarName), SuggestMCPServer(deployment))
	require.False(t, SuggestMCPServer(cloud))
	writeSidecarForInfoTest(t, deployment, MCPSidecarName, mcpTestDefinition)
	require.False(t, SuggestMCPServer(deployment))
	writeSidecarForInfoTest(t, deployment, MCPSidecarName, "enabled: false\n"+mcpTestDefinition)
	require.Equal(t, CatalogSupports(MCPSidecarName), SuggestMCPServer(deployment))
}
