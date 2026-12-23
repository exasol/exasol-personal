// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/spf13/cobra"
)

const sidecarPortsUsage = "Host ports to save, as comma-separated " +
	"<port-name>:<host-port> entries, for example mcp:14896"

const sidecarRestartGuidance = "Run `exasol stop` followed by `exasol start` " +
	"to restart the deployment and start the enabled sidecars."

const (
	sidecarWSLUpdateGuidance = "This usually means WSL is older than 2.7. " +
		"Update WSL from a Windows terminal with `wsl --update`, " +
		"then restart the deployment with `exasol stop%[1]s` and `exasol start%[1]s`."
	sidecarKernelGuidance = "This usually means the kernel lacks nftables support. " +
		"Update the kernel or switch Podman to iptables, " +
		"then restart the deployment with `exasol stop%[1]s` and `exasol start%[1]s`. See " +
		"https://exasol.github.io/exasol-personal/latest/troubleshooting/" +
		"#podman-could-not-set-up-the-deployment-network-nftables-error"
)

// nolint: gochecknoinits
func init() {
	rootCmd.AddCommand(newSidecarCommand(commonFlags))
}

func newSidecarCommand(flags *CommonFlags) *cobra.Command {
	command := &cobra.Command{
		Use: "sidecar", Short: "Manage deployment sidecars from the built-in catalog",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error { return command.Help() },
	}
	list := &cobra.Command{
		Use: "list", Short: "List catalog sidecars and deployment enablement", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			result, err := deploy.ListSidecars(flags.Deployment())
			if err != nil {
				return err
			}
			if flags.OutputJson {
				return addJSONTerminalOutput(result)
			}
			addTerminalOutput(formatSidecarList(result))

			return nil
		},
	}
	requireNoDeploymentLock(command)
	// Listing serves the catalog itself, so it answers before a deployment exists.
	requireDeploymentLock(list, locking.Shared)
	addSidecarSubcommand(command, list, flags, false)
	for _, child := range []*cobra.Command{
		newSidecarEnableCommand(flags, ""),
		newSidecarStatusCommand(flags, ""),
		newSidecarDisableCommand(flags, ""),
	} {
		requireDeploymentLock(child, locking.Exclusive)
		addSidecarSubcommand(command, child, flags, true)
	}
	command.AddCommand(newSidecarConfigCommand(flags))

	return command
}

const (
	sidecarPortsOption = "ports"
	// A sidecar name and an option name.
	sidecarConfigArgs = 2
)

func newSidecarConfigCommand(flags *CommonFlags) *cobra.Command {
	command := &cobra.Command{
		Use: "config", Short: "Manage a saved sidecar's host ports", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error { return command.Help() },
	}
	get := &cobra.Command{
		Use: "get <name> [ports]", Short: "Show a saved sidecar's host ports",
		Args: cobra.RangeArgs(1, sidecarConfigArgs),
		RunE: func(command *cobra.Command, args []string) error {
			if err := requireSidecarPortsOption(args[1:]); err != nil {
				return err
			}
			result, err := deploy.GetSidecarConfiguration(
				command.Context(), flags.Deployment(), args[0],
			)

			return renderSidecarConfiguration(result, err, flags)
		},
	}
	var ports string
	set := &cobra.Command{
		Use: "set <name>", Short: "Save a sidecar's host ports",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if ports == "" {
				return errors.New("--ports is required")
			}
			result, err := deploy.ConfigureSidecarPorts(
				command.Context(), flags.Deployment(), args[0], ports,
			)

			return renderSidecarConfiguration(result, err, flags)
		},
	}
	set.Flags().StringVar(&ports, "ports", "", sidecarPortsUsage)
	var all bool
	reset := &cobra.Command{
		Use: "reset <name> (ports | --all)", Short: "Select free host ports for a saved sidecar",
		Args: cobra.RangeArgs(1, sidecarConfigArgs),
		RunE: func(command *cobra.Command, args []string) error {
			if len(args) == 1 && !all {
				return errors.New("provide option names to reset, or pass --all")
			}
			if err := requireSidecarPortsOption(args[1:]); err != nil {
				return err
			}
			result, err := deploy.ConfigureSidecarPorts(
				command.Context(), flags.Deployment(), args[0], "",
			)

			return renderSidecarConfiguration(result, err, flags)
		},
	}
	reset.Flags().BoolVar(&all, "all", false, "Reset all options")
	requireNoDeploymentLock(command)
	for _, child := range []*cobra.Command{get, set, reset} {
		requireDeploymentLock(child, locking.Exclusive)
		addSidecarSubcommand(command, child, flags, true)
	}

	return command
}

func requireSidecarPortsOption(options []string) error {
	for _, option := range options {
		if option != sidecarPortsOption {
			return fmt.Errorf("unknown sidecar option %q; supported options: %s",
				option, sidecarPortsOption)
		}
	}

	return nil
}

func renderSidecarConfiguration(
	result deploy.SidecarConfiguration, err error, flags *CommonFlags,
) error {
	if err != nil {
		addDeploymentRecoveryCallToActionFor(err, flags.Selection())

		return err
	}
	if flags.OutputJson {
		return addJSONTerminalOutput(result)
	}
	addTerminalOutput(fmt.Sprintf(
		"Sidecar %s configuration:\n  %s = %s", result.Name, sidecarPortsOption, result.Ports,
	))
	if result.ApplyCommand != "" {
		addTerminalCallToAction(configurationGuidance(result.ApplyCommand))
	}
	if result.Applied {
		addTerminalCallToAction(fmt.Sprintf(sidecarAppliedGuidance,
			result.Name, sidecarStatusCommand(result.Name)+flags.Selection()))
	}

	return nil
}

func addSidecarSubcommand(
	parent, child *cobra.Command, flags *CommonFlags, needsDeployment bool,
) {
	child.SilenceUsage = true
	requireDefaultDeploymentCompatibility(child)
	if needsDeployment {
		requireInitializedDeploymentDir(child)
		requireDeploymentFileLogging(child)
	}
	registerDeploymentDirFlag(child, flags)
	registerOutputFlags(child, flags)
	parent.AddCommand(child)
}

// A non-empty fixed name binds the command to that sidecar and drops the name
// argument.
func newSidecarEnableCommand(flags *CommonFlags, fixed string) *cobra.Command {
	var noWait bool
	var ports string
	command := newSidecarActionCommand(
		flags,
		fixed,
		"enable",
		"Enable a catalog sidecar and wait until it serves",
		func(
			ctx context.Context, deployment config.DeploymentDir, name string,
		) (deploy.SidecarResult, error) {
			result, err := deploy.EnableSidecar(ctx, deployment, name, ports, !noWait)
			if err == nil {
				addSidecarHealthCallToAction(result, deployment.CLISelection())
			}

			return result, err
		},
	)
	command.Flags().BoolVar(
		&noWait, "no-wait", false,
		"Return without waiting for a starting sidecar to serve",
	)
	command.Flags().StringVar(&ports, "ports", "", sidecarPortsUsage)

	return command
}

const (
	sidecarStartingGuidance = "Sidecar %s is still starting. " +
		"Run `%s` to check whether it is serving."
	sidecarAppliedGuidance = "Sidecar %s now publishes these ports. " +
		"Run `%s` to check whether it is serving."
	sidecarFailingGuidance = "Sidecar %s is not serving. Address the probe failure, " +
		"then run `%s` to check it again."
	mcpServingGuidance = "Run `exasol mcp instructions%s` " +
		"to show setup instructions for your AI client."
)

func addSidecarHealthCallToAction(result deploy.SidecarResult, selection string) {
	status := sidecarStatusCommand(result.Name) + selection
	switch result.Health {
	case "starting":
		addTerminalCallToAction(fmt.Sprintf(sidecarStartingGuidance, result.Name, status))
	case "failing":
		addTerminalCallToAction(fmt.Sprintf(sidecarFailingGuidance, result.Name, status))
	case "serving":
		if isMCPCommandTarget(result.Name) {
			addTerminalCallToAction(fmt.Sprintf(mcpServingGuidance, selection))
		}
	default:
	}
}

func isMCPCommandTarget(name string) bool {
	return name == deploy.MCPSidecarName && deploy.CatalogSupports(deploy.MCPSidecarName)
}

func sidecarStatusCommand(name string) string {
	if isMCPCommandTarget(name) {
		return "exasol mcp status"
	}

	return "exasol sidecar status " + name
}

func newSidecarDisableCommand(flags *CommonFlags, fixed string) *cobra.Command {
	var remove bool
	command := newSidecarActionCommand(
		flags,
		fixed,
		"disable",
		"Disable a sidecar and remove its runtime resources",
		func(
			ctx context.Context, deployment config.DeploymentDir, name string,
		) (deploy.SidecarResult, error) {
			if remove {
				return deploy.RemoveSidecar(ctx, deployment, name)
			}

			return deploy.DisableSidecar(ctx, deployment, name)
		},
	)
	command.Flags().BoolVar(
		&remove, "remove", false,
		"Also delete the saved definition",
	)

	return command
}

// newSidecarStatusCommand reports one sidecar, or every enabled one.
func newSidecarStatusCommand(flags *CommonFlags, fixed string) *cobra.Command {
	use, arguments := "status [name]", cobra.MaximumNArgs(1)
	if fixed != "" {
		use, arguments = "status", cobra.NoArgs
	}

	return &cobra.Command{
		Use:   use,
		Short: "Show sidecar state and published endpoints",
		Args:  arguments,
		RunE: func(command *cobra.Command, args []string) error {
			if fixed != "" {
				args = []string{fixed}
			}
			if len(args) == 1 {
				result, err := deploy.GetSidecarStatus(
					command.Context(), flags.Deployment(), args[0],
				)
				if err != nil {
					addDeploymentRecoveryCallToActionFor(err, flags.Selection())

					return err
				}

				return renderSidecarResult(result, flags.OutputJson)
			}
			results, err := deploy.GetAllSidecarStatus(command.Context(), flags.Deployment())
			if err != nil {
				addDeploymentRecoveryCallToActionFor(err, flags.Selection())

				return err
			}

			return renderSidecarResults(results, flags.OutputJson)
		},
	}
}

func renderSidecarResults(results []deploy.SidecarResult, jsonOutput bool) error {
	if jsonOutput {
		return addJSONTerminalOutput(results)
	}
	if len(results) == 0 {
		addTerminalOutput("No sidecars are enabled for this deployment.")

		return nil
	}
	blocks := make([]string, 0, len(results))
	for _, result := range results {
		if result.RestartRequired {
			addTerminalCallToAction(sidecarRestartGuidance)
		}
		addSidecarDeferredCallToAction(result)
		blocks = append(blocks, formatSidecarResult(result))
	}
	addTerminalOutput(strings.Join(blocks, "\n\n"))

	return nil
}

func newSidecarActionCommand(
	flags *CommonFlags,
	fixed, name, description string,
	action func(context.Context, config.DeploymentDir, string) (deploy.SidecarResult, error),
) *cobra.Command {
	use, arguments := name+" <name>", cobra.ExactArgs(1)
	if fixed != "" {
		use, arguments = name, cobra.NoArgs
	}

	return &cobra.Command{
		Use: use, Short: description, Args: arguments,
		RunE: func(command *cobra.Command, args []string) error {
			target := fixed
			if target == "" {
				target = args[0]
			}
			result, err := action(command.Context(), flags.Deployment(), target)
			if err != nil {
				addDeploymentRecoveryCallToActionFor(err, flags.Selection())
				return err
			}

			return renderSidecarResult(result, flags.OutputJson)
		},
	}
}

const sidecarDeferredGuidance = "Sidecar %s will run after the next " +
	"`exasol deploy` or `exasol start`."

// addSidecarDeferredCallToAction answers the question enable leaves open on a
// deployment whose database is not running.
func addSidecarDeferredCallToAction(result deploy.SidecarResult) {
	if result.Enabled && !result.Running && result.LastOperationError == "" {
		addTerminalCallToAction(fmt.Sprintf(sidecarDeferredGuidance, result.Name))
	}
}

func renderSidecarResult(result deploy.SidecarResult, jsonOutput bool) error {
	if result.RestartRequired {
		addTerminalCallToAction(sidecarRestartGuidance)
	}
	addSidecarDeferredCallToAction(result)
	if jsonOutput {
		return addJSONTerminalOutput(result)
	}
	addTerminalOutput(formatSidecarResult(result))

	return nil
}

func formatSidecarResult(result deploy.SidecarResult) string {
	if result.NothingToRemove {
		return fmt.Sprintf("Sidecar %s is already disabled; nothing to remove.", result.Name)
	}
	if result.Invalid {
		return fmt.Sprintf("%s: invalid\nFailure: %s", result.Name, result.Error)
	}
	enablement := "disabled"
	if result.Enabled {
		enablement = "enabled"
	}
	lines := []string{
		fmt.Sprintf("%s: %s", result.Name, enablement),
		"State: " + result.State,
		"Reconciliation: " + result.Reconciliation,
	}
	if result.Health != "" {
		lines = append(lines, "Health: "+result.Health)
	}
	if result.HealthError != "" {
		lines = append(lines, "Probe failure: "+result.HealthError)
	}
	for _, endpoint := range result.Endpoints {
		address := endpoint.URL
		if address == "" {
			address = net.JoinHostPort(endpoint.IP, strconv.Itoa(endpoint.Port))
		}
		lines = append(lines, "Endpoint: "+address)
	}
	if result.State == "exited" {
		lines = append(lines, fmt.Sprintf("Exit code: %d", result.ExitCode))
	}
	if result.Error != "" {
		lines = append(lines, "Failure: "+result.Error)
	}
	if result.LastOperationError != "" {
		lines = append(lines, "Unresolved operation failure: "+result.LastOperationError)
	}

	return strings.Join(lines, "\n")
}

func formatSidecarList(entries []deploy.SidecarAvailability) string {
	if len(entries) == 0 {
		return "No sidecars are available in this launcher's catalog."
	}
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		state := "disabled"
		if entry.Enabled {
			state = "enabled"
		}
		if entry.Error != "" {
			state = "invalid"
		}
		if !entry.Supported {
			state += ", unsupported architecture"
		}
		lines = append(lines, fmt.Sprintf("%s (%s): %s [%s]", entry.Name,
			strings.Join(entry.Architectures, ", "), entry.Description, state))
		if entry.Ports != "" {
			lines = append(lines, fmt.Sprintf("  %s = %s", sidecarPortsOption, entry.Ports))
		}
		if entry.Error != "" {
			lines = append(lines, "  Failure: "+entry.Error)
		}
	}

	return strings.Join(lines, "\n")
}
