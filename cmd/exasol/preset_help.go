// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/spf13/cobra"
)

// presetCommandLongDesc assembles the long help of a command that takes preset arguments:
// the command's own description, then a section about the presets, then the tip pointing at
// preset discovery. Both the generic and the preset-specific help are built through here so
// the order of the sections has one owner.
func presetCommandLongDesc(baseDesc, presetSection string) string {
	return baseDesc + presetSection + presetDiscoveryTipHelp
}

// presetHelpSelection records the presets selected on the command line, in order.
//
// The labels are the arguments as typed. Resolving a preset canonicalizes a local path and
// resolves a remote preset into the artifact cache, neither of which the user wrote, so the
// resolved reference is used to read manifests while the label is what help echoes back.
type presetHelpSelection struct {
	Refs   []deploy.PresetRef
	Labels []string
}

// selectedPresetHelp holds the preset selection scanned from the raw arguments before Cobra
// parses them. It is recorded separately from the preset variable flags because a preset
// that declares no variables registers no flags.
var selectedPresetHelp *presetHelpSelection

// preparePresetHelpSelection records the preset selection that preset-specific help
// describes. A selection that cannot be resolved leaves the generic help in place.
//
// Only an explicit help request scans: resolving a preset argument reaches the resource
// manager, which re-fetches an artifact that carries no checksum, so scanning
// unconditionally would add a download to every normal init or deploy.
func preparePresetHelpSelection(ctx context.Context, args []string) {
	if !rawArgsRequestHelp(args) {
		return
	}

	positionals, err := scanPresetPositionals(args)
	if err != nil || len(positionals) == 0 {
		return
	}
	refs, err := resolvePresetRefs(ctx, positionals)
	if err != nil {
		return
	}

	labels := make([]string, len(positionals))
	for index, positional := range positionals {
		labels[index] = strings.TrimSpace(positional)
	}
	selectedPresetHelp = &presetHelpSelection{Refs: refs, Labels: labels}
}

// deferPresetHelpText completes cmd's Long text the first time its help is actually
// requested, rather than unconditionally at process startup (package init() runs for
// every invocation regardless of which subcommand is selected, and has no
// request context to resolve presets with): resolving presets goes through the resource
// cache, which bumps each preset's last-used bookkeeping as a side effect.
//
// baseDesc is the part of the long description that preset-specific help keeps.
func deferPresetHelpText(cmd *cobra.Command, baseDesc string) {
	defaultHelpFunc := cmd.HelpFunc()
	applied := false
	cmd.SetHelpFunc(func(helpCmd *cobra.Command, args []string) {
		if !applied {
			applyPresetHelpText(helpCmd, baseDesc)
			applied = true
		}
		defaultHelpFunc(helpCmd, args)
	})
}

func applyPresetHelpText(cmd *cobra.Command, baseDesc string) {
	ctx := cmd.Context()
	if selectedPresetHelp != nil &&
		applySelectedPresetHelp(ctx, cmd, baseDesc, *selectedPresetHelp) {
		return
	}

	appendGenericPresetHelp(ctx, cmd)
}

// applySelectedPresetHelp describes the selected presets in place of the overview of every
// embedded preset. It reports whether the selection could be described, so that help falls
// back to the overview rather than omitting a preset the usage line still advertises.
func applySelectedPresetHelp(
	ctx context.Context,
	cmd *cobra.Command,
	baseDesc string,
	selection presetHelpSelection,
) bool {
	manifests := make([]*presets.Manifest, len(selection.Refs))
	for index, ref := range selection.Refs {
		manifest, err := readManifestForRef(ctx, ref)
		if err != nil {
			return false
		}
		manifests[index] = manifest
	}
	compatible := compatiblePresetNames(ctx, selection.Refs, manifests)

	cmd.Long = presetCommandLongDesc(
		baseDesc, renderSelectedPresetHelp(selection, manifests, compatible),
	)
	cmd.Use = selectedPresetUseLine(cmd.Name(), selection)
	cmd.Example = selectedPresetExamples(cmd.Name(), selection, compatible)

	return true
}

func appendGenericPresetHelp(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = strings.TrimRight(cmd.Long, "\n") +
		"\n\t" + presetNamesForHelp(presets.ListEmbeddedPresets(ctx))
	if matrix := embeddedPresetCompatibilityMatrix(ctx); matrix != "" {
		cmd.Long = strings.TrimRight(cmd.Long, "\n") +
			"\n\n\t" + strings.ReplaceAll(matrix, "\n", "\n\t")
	}
}

func renderSelectedPresetHelp(
	selection presetHelpSelection, manifests []*presets.Manifest, compatible []string,
) string {
	var builder strings.Builder
	for index, manifest := range manifests {
		_, _ = fmt.Fprintf(&builder, "\n\tPreset `%s`:\n", selection.Labels[index])
		if description := strings.TrimSpace(manifest.Description); description != "" {
			_, _ = fmt.Fprintf(&builder, "\t  %s\n", description)
		}
	}
	_, _ = fmt.Fprintf(
		&builder,
		"\n\tCompatible presets: %s\n",
		compatiblePresetsForHelp(compatible),
	)

	return builder.String()
}

// compatiblePresetNames lists the embedded presets, other than the selected ones, whose
// requirements the selected presets provide.
func compatiblePresetNames(
	ctx context.Context, selected []deploy.PresetRef, manifests []*presets.Manifest,
) []string {
	provided := map[string]bool{}
	for _, manifest := range manifests {
		for _, capability := range providedCapabilities(manifest) {
			provided[capability] = true
		}
	}

	names, embedded := readEmbeddedManifests(ctx)
	compatible := make([]string, 0, len(names))
	for _, name := range names {
		isSelected := slices.ContainsFunc(selected, func(ref deploy.PresetRef) bool {
			return !ref.IsPath() && ref.Name == name
		})
		if !isSelected && requirementsMet(embedded[name], provided) {
			compatible = append(compatible, name)
		}
	}

	return compatible
}

func compatiblePresetsForHelp(compatible []string) string {
	if len(compatible) == 0 {
		return "none"
	}

	return strings.Join(compatible, ", ")
}

func selectedPresetArgs(selection presetHelpSelection) string {
	args := make([]string, len(selection.Labels))
	for index, label := range selection.Labels {
		args[index] = shellQuotedPresetArg(label)
	}

	return strings.Join(args, " ")
}

func selectedPresetUseLine(commandName string, selection presetHelpSelection) string {
	return fmt.Sprintf(
		"%s %s [preset name-or-path]...", commandName, selectedPresetArgs(selection),
	)
}

func selectedPresetExamples(
	commandName string, selection presetHelpSelection, compatible []string,
) string {
	example := fmt.Sprintf("  exasol %s %s", commandName, selectedPresetArgs(selection))
	if len(compatible) == 0 {
		return example
	}

	return example + "\n" + example + " " + shellQuotedPresetArg(compatible[0])
}

// shellQuotedPresetArg wraps a preset argument in double quotes when it contains
// whitespace, so that an example stays one argument when it is copied into a shell. Double
// quotes group an argument in POSIX shells, cmd.exe, and PowerShell alike.
func shellQuotedPresetArg(arg string) string {
	if !strings.ContainsAny(arg, " \t") {
		return arg
	}

	return `"` + arg + `"`
}

func readManifestForRef(ctx context.Context, ref deploy.PresetRef) (*presets.Manifest, error) {
	dir, err := presets.Dir(ctx, ref)
	if err != nil {
		return nil, err
	}

	return presets.ReadManifest(dir)
}

// readEmbeddedManifests returns the names of the embedded presets with a readable
// manifest, and those manifests by name.
func readEmbeddedManifests(ctx context.Context) ([]string, map[string]*presets.Manifest) {
	names := []string{}
	manifests := map[string]*presets.Manifest{}
	for _, name := range presets.ListEmbeddedPresets(ctx) {
		manifest, err := readManifestForRef(ctx, deploy.PresetRef{Name: name})
		if err != nil {
			continue
		}
		names = append(names, name)
		manifests[name] = manifest
	}
	slices.Sort(names)

	return names, manifests
}

func providedCapabilities(manifest *presets.Manifest) []string {
	if manifest.Compatibility == nil {
		return nil
	}

	return manifest.Compatibility.Provides
}

func requiredCapabilities(manifest *presets.Manifest) []string {
	if manifest.Compatibility == nil {
		return nil
	}

	return manifest.Compatibility.Requires
}

// requirementsMet reports whether a preset with requirements has all of them provided.
func requirementsMet(manifest *presets.Manifest, provided map[string]bool) bool {
	required := requiredCapabilities(manifest)
	if len(required) == 0 {
		return false
	}
	for _, capability := range required {
		if !provided[strings.TrimSpace(capability)] {
			return false
		}
	}

	return true
}

// embeddedPresetCompatibilityMatrix shows which embedded presets that provide capabilities
// (rows) meet the requirements of the embedded presets that require them (columns).
func embeddedPresetCompatibilityMatrix(ctx context.Context) string {
	names, manifests := readEmbeddedManifests(ctx)
	var providers, requirers []string
	for _, name := range names {
		if len(providedCapabilities(manifests[name])) > 0 {
			providers = append(providers, name)
		}
		if len(requiredCapabilities(manifests[name])) > 0 {
			requirers = append(requirers, name)
		}
	}
	if len(providers) == 0 || len(requirers) == 0 {
		return ""
	}

	const compatibleCell = "yes"
	firstColumnWidth := len("preset")
	for _, provider := range providers {
		firstColumnWidth = max(firstColumnWidth, len(provider))
	}

	var builder strings.Builder
	_, _ = builder.WriteString("Compatibility matrix (embedded presets):\n")
	_, _ = fmt.Fprintf(&builder, "  %-*s", firstColumnWidth, "preset")
	for _, requirer := range requirers {
		_, _ = fmt.Fprintf(&builder, "  %-*s", max(len(requirer), len(compatibleCell)), requirer)
	}
	_ = builder.WriteByte('\n')
	for _, provider := range providers {
		provided := map[string]bool{}
		for _, capability := range providedCapabilities(manifests[provider]) {
			provided[strings.TrimSpace(capability)] = true
		}
		_, _ = fmt.Fprintf(&builder, "  %-*s", firstColumnWidth, provider)
		for _, requirer := range requirers {
			cell := "no"
			if requirementsMet(manifests[requirer], provided) {
				cell = compatibleCell
			}
			_, _ = fmt.Fprintf(&builder, "  %-*s", max(len(requirer), len(compatibleCell)), cell)
		}
		_ = builder.WriteByte('\n')
	}

	return strings.TrimRight(builder.String(), "\n")
}
