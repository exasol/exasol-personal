// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"os"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/spf13/cobra"
)

const (
	minPresetArgs = 1
	maxPresetArgs = 2

	infrastructurePresetArgIndex = 0
	installationPresetArgIndex   = 1
)

var initCmdShortDesc = `Initialize a new deployment directory`

// deploymentDirectoryResolutionHelp is built at startup (not a const) because
// it interpolates the launcher's default and named deployment directory
// paths using the current platform's real path conventions.
var deploymentDirectoryResolutionHelp = fmt.Sprintf(`
	If --deployment-dir is not provided and the current directory is not a deployment directory,
	uses %s. Pass --deployment <name> (-d <name>) to use
	%s%c<name> instead.
`, defaultDeploymentDirDisplayPath(), deploymentsRootDisplayPath(), os.PathSeparator)

// presetArgumentsHelp and presetDiscoveryTipHelp are separate fragments because
// preset-specific help substitutes the selected preset's description for the positional
// argument explanation while keeping the discovery tip (see applySelectedPresetHelp).
const (
	presetArgumentsHelp = `
	Preset arguments:
	  - The first argument selects the infrastructure preset (required).
	  - The optional second argument selects the installation preset.

	Each argument can be either an embedded preset name (e.g. "aws") or a preset directory path.
	To force path selection, pass a path-like value such as "./my-preset" or "/abs/path/to/preset".
`
	presetDiscoveryTipHelp = `
	Tip: use "exasol presets" to discover and export presets.
	`
)

// initCmdBaseDesc is the part of the long description that preset-specific help keeps.
var initCmdBaseDesc = initCmdShortDesc + `

	Extracts the specified infrastructure and installation presets into the deployment directory.
	For an already initialized deployment with the same presets, supplied configuration
	flags update only the selected parameters. Omitted parameters keep their values.
	To switch presets, run exasol destroy --remove first, or exasol remove if the
	deployment resources are already gone.` +
	deploymentDirectoryResolutionHelp

var initCmdLongDesc = presetCommandLongDesc(initCmdBaseDesc, presetArgumentsHelp)

var initCmd = &cobra.Command{
	Use:   "init <infra preset name-or-path> [install preset name-or-path]",
	Short: initCmdShortDesc,
	Long:  initCmdLongDesc,
	Example: "  exasol init " + presets.DefaultInfrastructure + "\n" +
		"  exasol init " + presets.DefaultInfrastructure + " " +
		presets.DefaultInstallation + "\n" +
		"  exasol init ./my-infra-preset ./my-install-preset",
	Args:    cobra.RangeArgs(minPresetArgs, maxPresetArgs),
	GroupID: rootCmdGroupEssential,
}

// nolint: gochecknoinits
func init() {
	// Init creates the deployment directory state; if a deployment directory already
	// exists, the compatibility check protects against operating on an incompatible
	// deployment.
	requireDefaultDeploymentCompatibility(initCmd)
	requireDeploymentFileLogging(initCmd)

	// Embedded preset names and the compatibility matrix are appended to help
	// text lazily (see deferPresetHelpText) since resolving them needs a
	// request context this package-init function doesn't have.
	deferPresetHelpText(initCmd, initCmdBaseDesc)

	initCmd.RunE = func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true

		deployment := commonFlags.Deployment()
		wasInitialized, err := config.HasExasolPersonalStateFile(deployment)
		if err != nil {
			return err
		}
		infraVars := collectInfrastructureVariableOverrides(cmd)
		installVars := collectInstallationVariableOverrides(cmd)
		infraPreset, err := resolvePresetRef(
			cmd.Context(),
			args[0],
			presets.PresetTypeInfrastructure,
		)
		if err != nil {
			return err
		}
		installPreset, err := resolveInstallationPresetRef(cmd.Context(), args, 1, infraPreset)
		if err != nil {
			return err
		}

		if wasInitialized {
			return runInitForInitializedDeployment(
				cmd,
				deployment,
				infraPreset,
				installPreset,
				infraVars,
				installVars,
			)
		}

		return runInitForFreshDeployment(
			cmd,
			deployment,
			infraPreset,
			installPreset,
			infraVars,
			installVars,
		)
	}

	registerInitFlags(initCmd, commonFlags)
	registerDeploymentDirFlag(initCmd, commonFlags)
	requireDeploymentLock(initCmd, locking.Exclusive)
	createDeploymentDirBeforeLock(initCmd)
	rootCmd.AddCommand(initCmd)
}

func runInitForInitializedDeployment(
	cmd *cobra.Command,
	deployment config.DeploymentDir,
	infraPreset deploy.PresetRef,
	installPreset deploy.PresetRef,
	infraVars map[string]string,
	installVars map[string]string,
) error {
	if err := ensureRequestedPresetsMatchInitializedDeployment(
		cmd.Context(),
		deployment,
		infraPreset,
		installPreset,
	); err != nil {
		return err
	}
	if err := setupDeploymentLogSession(cmd, deployment); err != nil {
		return err
	}
	values, changed, err := applyConfigurationPatchIfProvided(cmd, infraVars, installVars)
	if err != nil {
		return err
	}
	if changed {
		addConfigurationChangedOutput(values)

		return nil
	}
	addTerminalNotice(
		"deployment directory is already initialized with the requested presets; " +
			"configuration was not changed.",
	)
	addTerminalCallToAction("Run `exasol config set` to update configuration.")

	return nil
}

func runInitForFreshDeployment(
	cmd *cobra.Command,
	deployment config.DeploymentDir,
	infraPreset deploy.PresetRef,
	installPreset deploy.PresetRef,
	infraVars map[string]string,
	installVars map[string]string,
) error {
	err := deploy.InitDeployment(
		cmd.Context(),
		deployment,
		deploy.InitOptions{
			InfrastructurePreset: infraPreset,
			InstallationPreset:   installPreset,
			InfraVars:            infraVars,
			InstallVars:          installVars,
			VersionCheckEnabled:  !commonFlags.NoLauncherVersionCheck,
			CurrentVersion:       CurrentLauncherVersion,
		},
	)
	if err != nil {
		return err
	}
	if err := setupDeploymentLogSession(cmd, deployment); err != nil {
		return err
	}
	addTerminalNotice(deploy.EulaNoticeText)

	return nil
}

func ensureRequestedPresetsMatchInitializedDeployment(
	ctx context.Context,
	deployment config.DeploymentDir,
	infraPreset deploy.PresetRef,
	installPreset deploy.PresetRef,
) error {
	if err := deploy.ValidatePresetSelection(ctx, infraPreset, installPreset); err != nil {
		return err
	}

	return deploy.EnsureDeploymentPresetIdentityMatches(
		ctx,
		deployment,
		infraPreset,
		installPreset,
	)
}
