// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"os"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/mcpclient"
	"github.com/stretchr/testify/require"
)

func TestMCPCommandBindsSidecarSubcommandsToTheMCPServer(t *testing.T) {
	t.Parallel()
	// Given
	command := newMCPCommand(&CommonFlags{})
	// When / Then
	for _, name := range []string{"enable", "status", "disable"} {
		child, _, err := command.Find([]string{name})
		require.NoError(t, err)
		require.Equal(t, name, child.Name())
		for _, flag := range []string{"deployment", "deployment-dir", "json"} {
			require.NotNil(t, child.Flags().Lookup(flag), "%s missing --%s", name, flag)
		}
		require.NoError(t, child.Args(child, nil))
		require.Error(t, child.Args(child, []string{"mcp"}))
		require.True(t, deploymentFileLoggingIsRequired(child))
	}
	enable, _, _ := command.Find([]string{"enable"})
	require.NotNil(t, enable.Flags().Lookup("no-wait"))
	disable, _, _ := command.Find([]string{"disable"})
	require.NotNil(t, disable.Flags().Lookup("remove"))
}

func TestFormatMCPInstructions(t *testing.T) {
	t.Parallel()
	// Given
	command := mcpclient.Instructions{Name: "Codex", Command: "codex mcp add x --url u"}
	file := mcpclient.Instructions{
		Name: "Cursor", File: "~/.cursor/mcp.json", Content: "{}\n", Note: "Restart it.",
	}
	// When / Then
	require.Equal(t,
		"Run this command to register the MCP server with Codex:\n\n  codex mcp add x --url u",
		formatMCPInstructions(command))
	require.Equal(t,
		"Add this entry to ~/.cursor/mcp.json for Cursor, keeping any servers already there:"+
			"\n\n{}\n\nRestart it.",
		formatMCPInstructions(file))
}

//nolint:paralleltest // queues guidance on the process-global terminal message queue
func TestMCPInstructionsRejectsUnknownClients(t *testing.T) {
	resetTerminalMessages()
	t.Cleanup(resetTerminalMessages)
	// Given
	command := newMCPInstructionsCommand(&CommonFlags{})
	// When
	err := command.RunE(command, []string{"unknown"})
	// Then
	require.ErrorContains(t, err, `no setup instructions for MCP client "unknown"`)
	require.ErrorContains(t, err, "instructions are available for: claude-code")
}

//nolint:paralleltest // queues guidance on the process-global terminal message queue
func TestRequireMCPDeploymentNamesTheUninitializedDirectory(t *testing.T) {
	resetTerminalMessages()
	t.Cleanup(resetTerminalMessages)
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	// When
	err := requireMCPDeployment(deployment, "codex")
	// Then
	require.ErrorContains(t, err, "no initialized deployment was found in")
	require.ErrorContains(t, err, deployment.Root())
	require.ErrorContains(t, err, "use the selected deployment's MCP endpoint")
}

func TestRequireMCPDeploymentAcceptsAnInitializedDirectory(t *testing.T) {
	t.Parallel()
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	require.NoError(t, os.WriteFile(deployment.ExasolPersonalStatePath(), []byte("{}"), 0o600))
	// When / Then
	require.NoError(t, requireMCPDeployment(deployment, "codex"))
}

//nolint:paralleltest // setTestHome, the held lock, and terminal messages are process state.
func TestMCPInstructionsListsClientsWhileAnotherLauncherChangesTheDeployment(t *testing.T) {
	resetTerminalMessages()
	t.Cleanup(resetTerminalMessages)
	// Given an initialized deployment that another launcher changes
	setTestHome(t, t.TempDir())
	deploymentDir := writeInitializedDeployment(t, testInfrastructureManifest)
	holdDeploymentForMCPTest(t, config.NewDeploymentDir(deploymentDir))
	flags := &CommonFlags{}
	instructions, _, err := newMCPCommand(flags).Find([]string{"instructions"})
	require.NoError(t, err)
	// Registering the flags resets them to their defaults.
	flags.DeploymentDir = deploymentDir
	instructions.SetContext(withTestLocker(t.Context()))

	// When the clients are listed
	lockErr := acquireDeploymentLock(instructions, flags.Deployment())
	t.Cleanup(releaseDeploymentLock)
	runErr := instructions.RunE(instructions, nil)

	// Then the listing does not wait for the deployment
	require.NoError(t, lockErr)
	require.NoError(t, runErr)
}

//nolint:paralleltest // setTestHome, the held lock, and terminal messages are process state.
func TestMCPInstructionsForAClientReadTheDeploymentUnderItsLock(t *testing.T) {
	resetTerminalMessages()
	t.Cleanup(resetTerminalMessages)
	// Given an initialized deployment that another launcher changes
	setTestHome(t, t.TempDir())
	deploymentDir := writeInitializedDeployment(t, testInfrastructureManifest)
	holdDeploymentForMCPTest(t, config.NewDeploymentDir(deploymentDir))
	command := newMCPInstructionsCommand(&CommonFlags{DeploymentDir: deploymentDir})
	ctx, cancel := context.WithTimeout(withTestLocker(t.Context()), otherLauncherWait)
	defer cancel()
	command.SetContext(ctx)

	// When instructions for a client are requested
	err := command.RunE(command, []string{mcpclient.IDs()[0]})

	// Then they fail with the in-use error
	var inUse *locking.InUseError
	require.ErrorAs(t, err, &inUse, "expected an in-use error, got %v", err)
}

func holdDeploymentForMCPTest(t *testing.T, deployment config.DeploymentDir) {
	t.Helper()
	other := locking.NewOSLocker()
	other.SetCommand("exasol deploy")
	handle, err := other.Lock(t.Context(), deployment.Root(), locking.Exclusive)
	require.NoError(t, err)
	t.Cleanup(func() { _ = handle.Release() })
}
