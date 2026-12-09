// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/spf13/cobra"
)

//nolint:paralleltest // Registration writes the flag registry that help rendering reads.
func TestUsageShowsOneParameterSectionPerPresetInOrder(t *testing.T) {
	// Given
	cmd := &cobra.Command{Use: "init"}
	cmd.SetUsageTemplate(customUsageTemplate)
	definition := &presets.VariableDef{Type: "string"}
	if err := registerVariableFlags(cmd, []presets.VariableFlag{
		{Preset: "second", Variable: "size", Flag: "second-size", Definition: definition},
		{Preset: "first", Variable: "size", Flag: "first-size", Definition: definition},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { delete(variableFlags, cmd) })

	// When
	usage := cmd.UsageString()

	// Then
	second := strings.Index(usage, "Parameters of preset `second`:\n      --second-size")
	first := strings.Index(usage, "Parameters of preset `first`:\n      --first-size")
	if second < 0 || first < 0 || second > first {
		t.Fatalf("expected one section per preset in registration order, got:\n%s", usage)
	}
}
