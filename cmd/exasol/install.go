// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/spf13/cobra"
)

var installCmdShortDesc = `Initialize, apply configuration, and deploy Exasol in one step`

// installCmdBaseDesc is the part of the long description that preset-specific help keeps.
var installCmdBaseDesc = installCmdShortDesc + `

	Initializes the deployment directory or applies supplied configuration, prepares infrastructure,
	and installs Exasol.
	Rerunning install with the same presets is safe for retrying failed deployments.
	To switch presets, run exasol destroy --remove first, or exasol remove if the
	deployment resources are already gone.` +
	deploymentDirectoryResolutionHelp

var installCmdLongDesc = presetCommandLongDesc(installCmdBaseDesc, presetArgumentsHelp)

var installCmd = &cobra.Command{
	Use:   "install <preset name-or-path>...",
	Short: installCmdShortDesc,
	Long:  installCmdLongDesc,
	Example: "  exasol install local\n" +
		"  exasol install aws ubuntu",
	Args:    cobra.MinimumNArgs(minPresetArgs),
	GroupID: rootCmdGroupEssential,
}

// nolint: gochecknoinits
func init() {
	// Install creates (init) and then operates on (deploy) the deployment directory.
	requireDeploymentFileLogging(installCmd)

	appendInstallCmdPresetHelp()

	// Run initialization
	installCmd.PreRunE = runInstallPreRun

	// Perform deployment after initialization completes.
	installCmd.PersistentPostRunE = runInstallPersistentPostRun

	// Make "install" runnable without subcommands; no-op RunE prevents usage output.
	// init runs in PreRunE, deploy runs in PersistentPostRunE
	installCmd.RunE = func(_ *cobra.Command, _ []string) error { return nil }

	requireDefaultDeploymentCompatibility(installCmd)
	registerInitFlags(installCmd, commonFlags)
	registerDeploymentDirFlag(installCmd, commonFlags)
	registerVerboseFlag(installCmd, commonFlags)
	registerUpdateLockfileFlag(installCmd, commonFlags)
	rootCmd.AddCommand(installCmd)
}

// appendInstallCmdPresetHelp defers appending the list of embedded presets and
// their compatibility matrix to the command's long description (see
// deferPresetHelpText).
func appendInstallCmdPresetHelp() {
	deferPresetHelpText(installCmd, installCmdBaseDesc)
}

func runInstallPreRun(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage = true

	deployment := commonFlags.Deployment()
	wasInitialized, err := config.HasExasolPersonalStateFile(deployment)
	if err != nil {
		return err
	}
	variables := collectVariableValues(cmd)
	selected, err := resolvePresetRefs(cmd.Context(), args)
	if err != nil {
		return err
	}

	if err := initializeInstall(cmd, deployment, wasInitialized, selected, variables); err != nil {
		return err
	}

	return setupDeploymentLogSession(cmd, deployment)
}

// initializeInstall either reconciles an already-initialized deployment with
// the requested presets, or creates a new deployment from scratch.
//
//nolint:revive // wasInitialized reflects on-disk deployment state, not internal control coupling.
func initializeInstall(
	cmd *cobra.Command,
	deployment config.DeploymentDir,
	wasInitialized bool,
	selected []deploy.PresetRef,
	variables map[string]string,
) error {
	if wasInitialized {
		if err := prepareInitializedInstall(cmd, deployment, selected, variables); err != nil {
			return fmt.Errorf("initialization failed: %w", err)
		}

		return nil
	}

	if err := deploy.InitDeployment(
		cmd.Context(),
		deployment,
		deploy.InitOptions{
			Presets:             selected,
			Variables:           variables,
			VersionCheckEnabled: !commonFlags.NoLauncherVersionCheck,
			CurrentVersion:      CurrentLauncherVersion,
		},
	); err != nil {
		return fmt.Errorf("initialization failed: %w", err)
	}

	return nil
}

func runInstallPersistentPostRun(cmd *cobra.Command, _ []string) error {
	deployment := commonFlags.Deployment()
	if err := deploy.Deploy(
		cmd.Context(),
		deployment,
		commonFlags.DeployVerbose,
		deploy.DeployOptions{
			UpdateLockfile: commonFlags.UpdateLockfile,
			RuntimePreparation: hostRuntimePreparationOptions(
				cmd, rootOpts.ApprovalMode(),
			),
		},
	); err != nil {
		return installDeploymentFailure(err)
	}

	err := addConnectionInstructionsTerminalOutput(deployment)
	if err != nil {
		return fmt.Errorf("failed to print deployment info: %w", err)
	}
	addTerminalNotice(deploy.EulaNoticeText)

	return nil
}

func installDeploymentFailure(cause error) error {
	err := fmt.Errorf("deployment failed: %w", cause)
	addDeploymentRecoveryCallToAction(err)

	return err
}

func prepareInitializedInstall(
	cmd *cobra.Command,
	deployment config.DeploymentDir,
	selected []deploy.PresetRef,
	variables map[string]string,
) error {
	if err := deploy.EnsureDeploymentPresetIdentityMatches(
		cmd.Context(), deployment, selected,
	); err != nil {
		return err
	}
	_, _, err := applyConfigurationPatchIfProvided(cmd, variables)

	return err
}
