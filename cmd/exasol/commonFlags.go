// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/spf13/cobra"
)

// CommonFlags contains CLI flag values.
//
// Keeping state and registration separate (via pointers to this struct) makes it easy
// to write unit tests in parallel: tests can create a fresh CommonFlags and register
// flags against test commands without touching shared globals.
type CommonFlags struct {
	// Global flags
	LogLevel string

	// Common flags for commands that interact with a deployment directory
	DeploymentDir  string
	DeploymentName string

	// Common flags for initialization (init and install)
	NoLauncherVersionCheck bool

	// Common flags for commands that could produced JSON
	OutputJson bool

	// Common flags for deploy-like commands (deploy + install).
	DeployVerbose bool
	// UpdateLockfile lets OpenTofu presets update their provider lock files.
	UpdateLockfile bool
}

// commonFlags is the default runtime instance used by the actual CLI commands.
// Unit tests should generally create their own FlagState instead of mutating this.
var commonFlags = &CommonFlags{}

// Selection repeats how the caller chose the deployment, so a printed hint
// stays runnable as written.
func (state *CommonFlags) Selection() string {
	switch {
	case state.DeploymentName != "":
		return " -d " + state.DeploymentName
	case state.DeploymentDir != "":
		return " --deployment-dir " + state.DeploymentDir
	default:
		return ""
	}
}

func (state *CommonFlags) Deployment() config.DeploymentDir {
	return config.NewDeploymentDir(state.DeploymentDir)
}

func registerLogLevelFlag(root *cobra.Command, state *CommonFlags) {
	root.PersistentFlags().StringVar(
		&state.LogLevel,
		"log-level",
		"",
		"Set log level: debug, info, warn, error",
	)
}

func registerVerboseFlag(cmd *cobra.Command, state *CommonFlags) {
	cmd.Flags().BoolVarP(
		&state.DeployVerbose,
		"verbose", "v", false,
		"Enable verbose output for deployment actions",
	)
}

func registerUpdateLockfileFlag(cmd *cobra.Command, state *CommonFlags) {
	cmd.Flags().BoolVar(
		&state.UpdateLockfile,
		"tofu-update-lockfile", false,
		"Let OpenTofu presets update their provider lock files during deployment",
	)
}

func registerDeploymentDirFlag(cmd *cobra.Command, state *CommonFlags) {
	AbsDirVar(
		cmd.Flags(),
		&state.DeploymentDir,
		deploymentDirFlagName,
		"",
		"",
		"Override the deployment directory selected automatically",
	)
	DeploymentNameVar(
		cmd.Flags(),
		&state.DeploymentName,
		deploymentNameFlagName,
		"d",
		fmt.Sprintf(
			"Select %s%c<name> as the deployment directory",
			deploymentsRootDisplayPath(), os.PathSeparator,
		),
	)
	cmd.MarkFlagsMutuallyExclusive(deploymentDirFlagName, deploymentNameFlagName)
}

func registerOutputFlags(cmd *cobra.Command, state *CommonFlags) {
	cmd.Flags().BoolVarP(
		&state.OutputJson,
		"json", "j", false,
		"Output in JSON format",
	)
}

func registerInitFlags(cmd *cobra.Command, state *CommonFlags) {
	cmd.Flags().BoolVar(
		&state.NoLauncherVersionCheck,
		"no-launcher-version-check",
		false,
		"Disable automatic version checking for new launcher releases",
	)
}
