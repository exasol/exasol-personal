// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

const embeddedPresetAppendixPartCount = 1

func renderPresetListJSON(writer io.Writer, catalog PresetCatalog) error {
	enc := json.NewEncoder(writer)
	enc.SetIndent("", "  ")

	return enc.Encode(catalog)
}

func formatPresetLine(preset Preset) string {
	text := strings.TrimSpace(preset.Name)
	desc := strings.TrimSpace(preset.Description)
	var suffix string
	switch {
	case text != "" && desc != "" && text != desc:
		suffix = text + ": " + desc
	case desc != "":
		suffix = desc
	case text != "":
		suffix = text
	default:
		suffix = "(no description)"
	}

	return fmt.Sprintf("  %s - %s\n", preset.ID, suffix)
}

func renderPresetSection(writer io.Writer, header string, presetsList []Preset) error {
	if _, err := fmt.Fprintf(writer, "%s\n", header); err != nil {
		return err
	}

	if len(presetsList) == 0 {
		_, err := fmt.Fprint(writer, "  (none)\n")
		return err
	}

	for _, p := range presetsList {
		if strings.TrimSpace(p.ID) == "" {
			continue
		}
		if _, err := fmt.Fprint(writer, formatPresetLine(p)); err != nil {
			return err
		}
	}

	return nil
}

func renderPresetListText(ctx context.Context, writer io.Writer, catalog PresetCatalog) error {
	if err := renderPresetSection(writer, "Presets:", catalog.Presets); err != nil {
		return err
	}

	return writePresetAppendix(ctx, writer, true)
}

//nolint:revive // wroteAny reflects prior output state, not internal control coupling.
func writePresetAppendix(ctx context.Context, writer io.Writer, wroteAny bool) error {
	appendix := embeddedPresetAppendixText(ctx)
	if appendix == "" {
		return nil
	}
	if wroteAny {
		if _, err := fmt.Fprintln(writer); err != nil {
			return err
		}
	}

	_, err := fmt.Fprintln(writer, appendix)

	return err
}

func embeddedPresetAppendixText(ctx context.Context) string {
	parts := make([]string, 0, embeddedPresetAppendixPartCount)

	if matrix := embeddedPresetCompatibilityMatrix(ctx); matrix != "" {
		parts = append(parts, matrix)
	}

	return strings.Join(parts, "\n\n")
}

var presetsListCmd = &cobra.Command{
	Use:   commandList,
	Short: "List available presets",
	Long: `List available embedded presets.

By default, the output is human-readable.
Use the '--json' option to print the output in JSON format.
`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cmd.SilenceUsage = true

		catalog := GetPresetCatalog(cmd.Context())

		if commonFlags.OutputJson {
			return addJSONTerminalOutput(catalog)
		}

		return addRenderedTerminalOutput(func(writer io.Writer) error {
			return renderPresetListText(cmd.Context(), writer, catalog)
		})
	},
}

func registerPresetsListCmd(parent *cobra.Command) {
	parent.AddCommand(presetsListCmd)

	registerOutputFlags(presetsListCmd, commonFlags)
}
