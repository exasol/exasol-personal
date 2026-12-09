// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strings"

	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// nolint: gochecknoinits
func init() {
	cobra.AddTemplateFunc("presetVariableSections", presetVariableSections)
	cobra.AddTemplateFunc("hasGlobalFlags", hasGlobalFlags)
	cobra.AddTemplateFunc("globalFlagUsages", globalFlagUsages)
	cobra.AddTemplateFunc("commandsInGroup", commandsInGroup)
	cobra.AddTemplateFunc("ungroupedCommands", ungroupedCommands)
	cobra.AddTemplateFunc("hasOtherLocalFlags", hasOtherLocalFlags)
	cobra.AddTemplateFunc("otherLocalFlagUsages", otherLocalFlagUsages)
}

func hasGlobalFlags(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}

	// Show inherited persistent flags (for subcommands) plus the local --help flag.
	if cmd.HasAvailableInheritedFlags() {
		return true
	}

	return cmd.Flags().Lookup("help") != nil
}

func globalFlagUsages(cmd *cobra.Command) string {
	if cmd == nil {
		return ""
	}

	flagset := pflag.NewFlagSet("global", pflag.ContinueOnError)

	cmd.InheritedFlags().VisitAll(func(flag *pflag.Flag) {
		if flag == nil {
			return
		}
		flagset.AddFlag(flag)
	})

	if helpFlag := cmd.Flags().Lookup("help"); helpFlag != nil {
		flagset.AddFlag(helpFlag)
	}

	return strings.TrimRight(flagset.FlagUsages(), "\n")
}

// presetVariableSection lists the variable flags of one preset in help.
type presetVariableSection struct {
	Title  string
	Usages string
}

func presetVariableSections(cmd *cobra.Command) []presetVariableSection {
	var sections []presetVariableSection
	var flagsets []*pflag.FlagSet
	for _, variable := range variableFlags[cmd] {
		flag := cmd.LocalNonPersistentFlags().Lookup(variable.Flag)
		if flag == nil {
			continue
		}
		if len(sections) == 0 || sections[len(sections)-1].Title != presetSectionTitle(variable) {
			sections = append(sections, presetVariableSection{Title: presetSectionTitle(variable)})
			flagset := pflag.NewFlagSet(variable.Preset, pflag.ContinueOnError)
			flagset.SortFlags = false
			flagsets = append(flagsets, flagset)
		}
		flagsets[len(flagsets)-1].AddFlag(flag)
	}
	for index := range sections {
		sections[index].Usages = strings.TrimRight(flagsets[index].FlagUsages(), "\n")
	}

	return sections
}

func presetSectionTitle(variable presets.VariableFlag) string {
	return fmt.Sprintf("Parameters of preset `%s`:", variable.Preset)
}

func isPresetVariableFlagName(cmd *cobra.Command, flagName string) bool {
	for _, variable := range variableFlags[cmd] {
		if variable.Flag == flagName {
			return true
		}
	}

	return false
}

func commandsInGroup(cmd *cobra.Command, groupID string) []*cobra.Command {
	if cmd == nil {
		return nil
	}

	cmds := make([]*cobra.Command, 0, len(cmd.Commands()))
	for _, cmd := range cmd.Commands() {
		if cmd == nil {
			continue
		}
		if !cmd.IsAvailableCommand() || cmd.IsAdditionalHelpTopicCommand() {
			continue
		}
		if cmd.GroupID != groupID {
			continue
		}
		cmds = append(cmds, cmd)
	}

	return cmds
}

func ungroupedCommands(cmd *cobra.Command) []*cobra.Command {
	if cmd == nil {
		return nil
	}

	cmds := make([]*cobra.Command, 0, len(cmd.Commands()))
	for _, cmd := range cmd.Commands() {
		if cmd == nil {
			continue
		}
		if !cmd.IsAvailableCommand() || cmd.IsAdditionalHelpTopicCommand() {
			continue
		}
		if cmd.GroupID != "" {
			continue
		}
		cmds = append(cmds, cmd)
	}

	return cmds
}

func hasOtherLocalFlags(cmd *cobra.Command) bool {
	for _, f := range otherLocalFlags(cmd) {
		if f != nil {
			return true
		}
	}

	return false
}

func otherLocalFlagUsages(cmd *cobra.Command) string {
	fs := pflag.NewFlagSet("other", pflag.ContinueOnError)
	for _, f := range otherLocalFlags(cmd) {
		fs.AddFlag(f)
	}

	return strings.TrimRight(fs.FlagUsages(), "\n")
}

func otherLocalFlags(cmd *cobra.Command) []*pflag.Flag {
	flags := []*pflag.Flag{}
	// Use LocalNonPersistentFlags so we don't include persistent ("global") flags
	// such as --log-level in the root command's local flags.
	cmd.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
		if flag == nil {
			return
		}
		if flag.Name == "help" {
			// Render --help under Global Flags.
			return
		}
		if isPresetVariableFlagName(cmd, flag.Name) {
			return
		}
		flags = append(flags, flag)
	})

	return flags
}

// nolint: revive, lll
const customUsageTemplate = `Usage:
	{{if .HasAvailableSubCommands}}{{.CommandPath}} [command] [flags]{{else}}{{.UseLine}}{{end}}

{{ if .HasAvailableSubCommands }}

{{- $cmd := . }}
{{- $np := .NamePadding }}
{{- range $g := $cmd.Groups }}
{{- $cmds := commandsInGroup $cmd $g.ID }}
{{- if gt (len $cmds) 0 }}{{$g.Title}}
{{- range $cmds }}
	{{rpad .Name $np }} {{.Short}}
{{- end }}
{{ "\n" }}

{{- end }}
{{- end }}

{{- $other := ungroupedCommands $cmd }}
{{- if gt (len $other) 0 }}Additional Commands:
{{- range $other }}
	{{rpad .Name $np }} {{.Short}}
{{- end }}
{{ "\n" }}

{{- end }}
{{- end }}

{{- if hasGlobalFlags .}}Global Flags:
{{globalFlagUsages . | trimTrailingWhitespaces}}

{{end}}{{range presetVariableSections .}}{{.Title}}
{{.Usages | trimTrailingWhitespaces}}

{{end}}{{if hasOtherLocalFlags .}}Flags:
{{otherLocalFlagUsages . | trimTrailingWhitespaces}}

{{end}}{{if .HasExample}}Examples:
{{.Example}}

{{end}}{{if .HasAvailableSubCommands}}Use "{{.CommandPath}} [command] --help" for more information about a command.
{{end}}`
