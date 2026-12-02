// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// nolint: paralleltest
func TestInfrastructureVariableFlagsTitle_IncludesPresetLabel(t *testing.T) {
	// Do not run in parallel: this test temporarily modifies global infraFlagToVarName.
	oldMap := infraFlagToVarName
	infraFlagToVarName = map[string]string{"dummy-infra": "dummy_infra"}
	t.Cleanup(func() { infraFlagToVarName = oldMap })

	cmd := &cobra.Command{Use: "init"}
	cmd.Flags().String("dummy-infra", "", "dummy infra")
	cmd.Annotations = map[string]string{infraPresetLabelAnnotationKey: "aws"}
	cmd.SetUsageTemplate(customUsageTemplate)

	usage := cmd.UsageString()
	if !strings.Contains(usage, "Infrastructure variable flags of preset `aws`:") {
		t.Fatalf("expected usage to contain preset label header, got:\n%s", usage)
	}
}

// nolint: paralleltest
func TestInfrastructureVariableFlagsTitle_FallsBackWhenLabelUnknown(t *testing.T) {
	// Do not run in parallel: this test temporarily modifies global infraFlagToVarName.
	oldMap := infraFlagToVarName
	infraFlagToVarName = map[string]string{"dummy-infra": "dummy_infra"}
	t.Cleanup(func() { infraFlagToVarName = oldMap })

	cmd := &cobra.Command{Use: "init"}
	cmd.Flags().String("dummy-infra", "", "dummy infra")
	cmd.SetUsageTemplate(customUsageTemplate)

	usage := cmd.UsageString()
	if !strings.Contains(usage, "Infrastructure variable flags:") {
		t.Fatalf("expected usage to contain fallback infra flags header, got:\n%s", usage)
	}
	if strings.Contains(usage, "Infrastructure variable flags of preset") {
		t.Fatalf("did not expect usage to contain preset label header, got:\n%s", usage)
	}
}

func TestUsageListsAliasesOnlyForCommandsThatHaveThem(t *testing.T) {
	t.Parallel()

	// Given
	aliased := &cobra.Command{Use: "filesystem", Aliases: []string{"fs"}}
	aliased.SetUsageTemplate(customUsageTemplate)
	plain := &cobra.Command{Use: "status"}
	plain.SetUsageTemplate(customUsageTemplate)

	// When
	aliasedUsage := aliased.UsageString()
	plainUsage := plain.UsageString()

	// Then
	if !strings.Contains(aliasedUsage, "Aliases:\n\tfilesystem, fs\n") {
		t.Fatalf("expected usage to list the aliases, got:\n%s", aliasedUsage)
	}
	if strings.Contains(plainUsage, "Aliases:") {
		t.Fatalf("did not expect usage to list aliases, got:\n%s", plainUsage)
	}
}

func TestUsageListsSubcommandsWithTheirAliases(t *testing.T) {
	t.Parallel()

	// Given
	parent := &cobra.Command{Use: "exasol"}
	parent.AddCommand(&cobra.Command{
		Use: "filesystem", Aliases: []string{"fs"}, Short: "Manage files",
		Run: func(*cobra.Command, []string) {},
	})
	parent.SetUsageTemplate(customUsageTemplate)

	// When
	usage := parent.UsageString()

	// Then
	if !strings.Contains(usage, "\tfilesystem  Manage files [aliases: fs]\n") {
		t.Fatalf("expected usage to list the command with its alias, got:\n%s", usage)
	}
}
