// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/spf13/cobra"
)

const unlockCmdShortDesc = `Clear a deployment lock of an older launcher version`

const unlockCmdLongDesc = unlockCmdShortDesc + `.

The launcher's own deployment locks end when the launcher exits. Older launcher
versions lock a deployment with a lock file in the deployment directory, which stays
behind when such a launcher crashes or is killed. This command removes that lock file
and reports whether it removed one. It fails while a launcher of this version uses
the deployment.

This command cannot detect whether an older launcher version is still running. Run
it only when no older launcher version uses the deployment.
`

var unlockCmd = &cobra.Command{
	Use:   "unlock",
	Short: unlockCmdShortDesc,
	Long:  unlockCmdLongDesc,
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cmd.SilenceUsage = true
		removed, err := locking.FromContext(cmd.Context()).
			ClearOlderVersionLocks(commonFlags.Deployment().Root())
		if err != nil {
			return err
		}
		if removed {
			addTerminalNotice("Removed the deployment lock of an older launcher version.")
		} else {
			addTerminalNotice(
				"There was no deployment lock of an older launcher version to remove.",
			)
		}

		return nil
	},
}

// nolint: gochecknoinits
func init() {
	requireDefaultDeploymentCompatibility(unlockCmd)
	requireInitializedDeploymentDir(unlockCmd)
	registerDeploymentDirFlag(unlockCmd, commonFlags)
	// It takes the deployment's exclusive lock itself, without waiting.
	requireNoDeploymentLock(unlockCmd)
	diagCmd.AddCommand(unlockCmd)
}
