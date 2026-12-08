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

var presetsListFlags = struct {
	TypeFilter string
}{}

const embeddedPresetAppendixPartCount = 1

func filterPresetCatalog(ctx context.Context, typeFilter string) (PresetCatalog, error) {
	filter := normalizePresetTypeFilter(typeFilter)
	cat := GetPresetCatalog(ctx)
	filtered := PresetCatalog{}

	if filter != "" {
		if _, ok := findPresetTypeHandler(filter); !ok {
			return PresetCatalog{}, fmt.Errorf(
				"invalid preset type %q (expected one of: %s)",
				typeFilter,
				allowedPresetTypes(),
			)
		}
	}

	for _, h := range presetTypeHandlers {
		if filter != "" && filter != h.Type {
			continue
		}
		h.SetOnCatalog(&filtered, h.GetFromCatalog(cat))
	}

	return filtered, nil
}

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

func renderPresetListText(
	ctx context.Context, writer io.Writer, typeFilter string, catalog PresetCatalog,
) error {
	filter := normalizePresetTypeFilter(typeFilter)
	if err := validateRenderPresetTypeFilter(filter, typeFilter); err != nil {
		return err
	}

	wroteAny, err := writeFilteredPresetSections(writer, filter, catalog)
	if err != nil {
		return err
	}

	if filter != "" {
		return nil
	}

	return writePresetAppendix(ctx, writer, wroteAny)
}

func validateRenderPresetTypeFilter(filter, typeFilter string) error {
	if filter == "" {
		return nil
	}
	if _, ok := findPresetTypeHandler(filter); !ok {
		return fmt.Errorf(
			"invalid preset type %q (expected one of: %s)",
			typeFilter,
			allowedPresetTypes(),
		)
	}

	return nil
}

// writeFilteredPresetSections writes one section per preset type handler that
// matches filter (all of them when filter is empty), separated by blank
// lines. It reports whether any section was written.
func writeFilteredPresetSections(
	writer io.Writer, filter string, catalog PresetCatalog,
) (bool, error) {
	wroteAny := false

	for _, handler := range presetTypeHandlers {
		if filter != "" && filter != handler.Type {
			continue
		}
		if wroteAny {
			if _, err := fmt.Fprintln(writer); err != nil {
				return wroteAny, err
			}
		}
		section := handler.GetFromCatalog(catalog)
		if err := renderPresetSection(writer, handler.Header, section); err != nil {
			return wroteAny, err
		}
		wroteAny = true
	}

	return wroteAny, nil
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

		catalog, err := filterPresetCatalog(cmd.Context(), presetsListFlags.TypeFilter)
		if err != nil {
			return err
		}

		if commonFlags.OutputJson {
			return addJSONTerminalOutput(catalog)
		}

		return addRenderedTerminalOutput(func(writer io.Writer) error {
			return renderPresetListText(cmd.Context(), writer, presetsListFlags.TypeFilter, catalog)
		})
	},
}

func registerPresetsListCmd(parent *cobra.Command) {
	requireNoDeploymentLock(presetsListCmd)
	parent.AddCommand(presetsListCmd)

	presetsListCmd.Flags().StringVarP(
		&presetsListFlags.TypeFilter,
		"type", "t", "",
		"Filter by preset type: infrastructure, installation",
	)

	registerOutputFlags(presetsListCmd, commonFlags)
}
