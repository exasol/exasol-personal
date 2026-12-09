// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/exasol/exasol-personal/internal/util"
	"github.com/spf13/cobra"
)

var presetsExportFlags = struct {
	To string
}{}

func requireEmptyDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("target directory %q does not exist", dir)
		}

		return fmt.Errorf("failed to access target directory %q: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("target path %q is not a directory", dir)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("failed to read target directory %q: %w", dir, err)
	}
	if len(entries) != 0 {
		return fmt.Errorf("target directory %q is not empty", dir)
	}

	return nil
}

var presetsExportCmd = &cobra.Command{
	Use:   "export <preset>",
	Short: "Export an embedded preset to a directory",
	Long: `Export an embedded preset to a local directory.

The target directory must exist and be empty.

By default, the current working directory is used.
`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true

		presetName := args[0]
		target := presetsExportFlags.To
		if strings.TrimSpace(target) == "" {
			target = "."
		}

		if err := requireEmptyDir(target); err != nil {
			return err
		}

		return exportEmbeddedPreset(cmd.Context(), presetName, target)
	},
}

func exportEmbeddedPreset(ctx context.Context, presetName, target string) error {
	presetName = strings.TrimSpace(presetName)
	if !slices.Contains(presets.ListEmbeddedPresets(ctx), presetName) {
		return fmt.Errorf("unknown preset %q", presetName)
	}
	dir, err := presets.Dir(ctx, presets.PresetRef{Name: presetName})
	if err != nil {
		return err
	}
	if err := util.CopyDir(dir, target); err != nil {
		return fmt.Errorf("failed to export preset %q: %w", presetName, err)
	}

	return nil
}

func registerPresetsExportCmd(parent *cobra.Command) {
	parent.AddCommand(presetsExportCmd)

	presetsExportCmd.Flags().StringVar(
		&presetsExportFlags.To,
		"to",
		"",
		"Target directory to export to (must be empty)",
	)
}
