// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/spf13/cobra"
)

const shellHostCmdShortDesc = "Establish a secure shell connection to a host node"

const shellHostCmdLongDesc = shellHostCmdShortDesc + `

Creates a secure host OS shell connection to a node in the active deployment.
If no specific node is specified, connects to the first node available.
Pass a command after -- to run it without opening an interactive shell.
`

var shellHostCmdOpts = struct {
	Node string
}{
	Node: "",
}

var shellHostCmd = &cobra.Command{
	Use:   "host [-- command...]",
	Short: shellHostCmdShortDesc,
	Long:  shellHostCmdLongDesc,
	Args:  cobra.ArbitraryArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		return deploy.OpenHostShell(
			cmd.Context(), commonFlags.Deployment(), shellHostCmdOpts.Node, args,
		)
	},
}

func registerShellHostFlags() {
	shellHostCmd.Flags().StringVarP(
		&shellHostCmdOpts.Node, "node", "n", "",
		"Name of the node to connect to. Connects to the first available node if not specified",
	)
}

// nolint: gochecknoinits
func init() {
	requireDefaultDeploymentCompatibility(shellHostCmd)
	requireInitializedDeploymentDir(shellHostCmd)
	registerShellHostFlags()
	registerDeploymentDirFlag(shellHostCmd, commonFlags)
	requireDeploymentLock(shellHostCmd, locking.Shared)
	shellRootCmd.AddCommand(shellHostCmd)
}
