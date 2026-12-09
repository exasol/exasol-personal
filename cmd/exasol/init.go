// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/spf13/cobra"
)

const minPresetArgs = 1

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
	  Each argument selects a preset; the deployment runs them in the order given.
	  A single preset adds the presets it names as defaults.

	Each argument can be either an embedded preset name (e.g. "aws") or a preset directory path.
	To force path selection, pass a path-like value such as "./my-preset" or "/abs/path/to/preset".
`
	presetDiscoveryTipHelp = `
	Tip: use "exasol presets" to discover and export presets.
	`
)

// initCmdBaseDesc is the part of the long description that preset-specific help keeps.
var initCmdBaseDesc = initCmdShortDesc + `

	Copies the specified presets and their dependencies into the deployment directory.
	For an already initialized deployment with the same presets, supplied configuration
	flags update only the selected parameters. Omitted parameters keep their values.
	To switch presets, run exasol destroy --remove first, or exasol remove if the
	deployment resources are already gone.` +
	deploymentDirectoryResolutionHelp

var initCmdLongDesc = presetCommandLongDesc(initCmdBaseDesc, presetArgumentsHelp)

var initCmd = &cobra.Command{
	Use:   "init <preset name-or-path>...",
	Short: initCmdShortDesc,
	Long:  initCmdLongDesc,
	Example: "  exasol init local\n" +
		"  exasol init aws ubuntu\n" +
		"  exasol init ./my-infra-preset ./my-install-preset",
	Args:    cobra.MinimumNArgs(minPresetArgs),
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
		variables := collectVariableValues(cmd)
		selected, err := resolvePresetRefs(cmd.Context(), args)
		if err != nil {
			return err
		}

		if wasInitialized {
			return runInitForInitializedDeployment(cmd, deployment, selected, variables)
		}

		return runInitForFreshDeployment(cmd, deployment, selected, variables)
	}

	registerInitFlags(initCmd, commonFlags)
	registerDeploymentDirFlag(initCmd, commonFlags)
	rootCmd.AddCommand(initCmd)
}

func runInitForInitializedDeployment(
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
	if err := setupDeploymentLogSession(cmd, deployment); err != nil {
		return err
	}
	values, changed, err := applyConfigurationPatchIfProvided(cmd, variables)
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
	selected []deploy.PresetRef,
	variables map[string]string,
) error {
	err := deploy.InitDeployment(
		cmd.Context(),
		deployment,
		deploy.InitOptions{
			Presets:             selected,
			Variables:           variables,
			VersionCheckEnabled: !commonFlags.NoLauncherVersionCheck,
			CurrentVersion:      CurrentLauncherVersion,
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
