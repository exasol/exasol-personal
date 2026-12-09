// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/spf13/cobra"
)

// variableFlags holds the preset variable flags registered on each command,
// in preset order.
var variableFlags = map[*cobra.Command][]presets.VariableFlag{}

const numberType = "number"

// numberFlag is a pflag.Value implementation that validates numbers without
// converting through float64 (to avoid precision loss).
type numberFlag struct {
	raw string
}

func (n *numberFlag) String() string {
	return n.raw
}

func (n *numberFlag) Set(str string) error {
	str = strings.TrimSpace(str)
	if str == "" {
		// Allow empty string to behave like "not set"; Cobra will check flag.Changed.
		n.raw = ""
		return nil
	}

	num := new(big.Float)
	if _, ok := num.SetString(str); !ok {
		return fmt.Errorf("invalid number %q", str)
	}

	n.raw = str

	return nil
}

func (*numberFlag) Type() string {
	return numberType
}

// prepareVariableFlags registers the variable flags of the selected presets
// before Cobra parses the arguments. Preset errors stay silent here, so help
// still renders and the command reports them.
func prepareVariableFlags(ctx context.Context, args []string) error {
	if selected, err := scanPresetSelection(ctx, args); err == nil {
		if composed, err := deploy.ComposePresets(ctx, selected); err == nil {
			flags := deploy.ComposedVariableFlags(composed)
			for _, cmd := range []*cobra.Command{initCmd, installCmd} {
				if err := registerVariableFlags(cmd, flags); err != nil {
					return err
				}
			}
		}
	}

	return prepareConfigSetVariableFlags(args)
}

func prepareConfigSetVariableFlags(args []string) error {
	if rawArgsRequestHelp(args) || !preregisteredCommandIs(args, configSetCmd) {
		return nil
	}

	deployment, err := deploymentDirFromRawArgs(args)
	if err != nil {
		return fmt.Errorf("cannot determine deployment directory for `config set`: %w", err)
	}
	composed, err := deploy.DeploymentPresets(deployment)
	if err != nil {
		// Fail with a clear message instead of silently registering no flags. Otherwise the
		// supplied options fail Cobra's flag parsing later as a misleading "unknown flag"
		// error before the initialized-deployment pre-run gate can explain the problem.
		return notADeploymentError(deployment)
	}

	return registerVariableFlags(configSetCmd, deploy.ComposedVariableFlags(composed))
}

func notADeploymentError(deployment config.DeploymentDir) error {
	return fmt.Errorf(
		"%w: %q\n"+
			"Run `exasol init` or `exasol install` there, "+
			"or pass --deployment-dir pointing to an existing deployment directory",
		deploy.ErrNotExasolPersonalDeploymentDirectory,
		deployment.Root(),
	)
}

// rawArgsRequestHelp reports whether the raw command-line args request help, in which
// case flag pre-registration must stay non-fatal so help can render.
func rawArgsRequestHelp(args []string) bool {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			return true
		}
	}

	return len(args) > 0 && args[0] == helpCommandName
}

func registerVariableFlags(cmd *cobra.Command, flags []presets.VariableFlag) error {
	for _, flag := range flags {
		if cmd.Flags().Lookup(flag.Flag) != nil || cmd.InheritedFlags().Lookup(flag.Flag) != nil {
			return fmt.Errorf(
				"preset variable flag name conflict: --%s is already defined (preset: %s)",
				flag.Flag,
				flag.Preset,
			)
		}
		usage := variableFlagUsage(flag.Definition)
		kind, err := flag.Definition.EffectiveType()
		if err != nil {
			return fmt.Errorf("variable %q of preset %q: %w", flag.Variable, flag.Preset, err)
		}
		switch kind {
		case "bool":
			cmd.Flags().Bool(flag.Flag, false, usage)
		case numberType:
			cmd.Flags().Var(&numberFlag{}, flag.Flag, usage)
		default:
			cmd.Flags().String(flag.Flag, "", usage)
		}
		cmd.Flags().Lookup(flag.Flag).DefValue = ""
		variableFlags[cmd] = append(variableFlags[cmd], flag)
	}

	return nil
}

func variableFlagUsage(definition *presets.VariableDef) string {
	usage := strings.TrimSpace(definition.Description)
	if usage == "" {
		usage = "Preset variable"
	}
	switch value := definition.Default.(type) {
	case nil:
	case string:
		usage += fmt.Sprintf(" (default: %q)", value)
	default:
		usage += fmt.Sprintf(" (default: %v)", value)
	}

	return usage
}

// collectVariableValues returns the raw values of the variable flags a user
// set, keyed by flag name.
func collectVariableValues(cmd *cobra.Command) map[string]string {
	values := map[string]string{}
	for _, variable := range variableFlags[cmd] {
		flag := cmd.Flags().Lookup(variable.Flag)
		if flag != nil && flag.Changed {
			values[variable.Flag] = flag.Value.String()
		}
	}

	return values
}

// scanPresetPositionals returns the positional arguments of the pre-registered command when
// that command takes preset arguments.
func scanPresetPositionals(args []string) ([]string, error) {
	// Handle "exasol help init local" form: strip the leading "help" token so the
	// preset scanner finds the actual command. Cobra registers its help subcommand
	// lazily inside ExecuteC, so rootCmd.Find won't resolve it at this point.
	if len(args) > 0 && args[0] == helpCommandName {
		args = args[1:]
	}
	cmd, remainingArgs := preregisteredCommand(args)
	if cmd != initCmd && cmd != installCmd {
		return nil, errors.New("no command with preset arguments found")
	}

	return preregisteredPositionals(cmd, remainingArgs)
}

func scanPresetSelection(ctx context.Context, args []string) ([]deploy.PresetRef, error) {
	positionals, err := scanPresetPositionals(args)
	if err != nil {
		return nil, err
	}
	if len(positionals) == 0 {
		return nil, errors.New("no preset provided")
	}

	return resolvePresetRefs(ctx, positionals)
}
