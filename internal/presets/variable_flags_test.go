// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"slices"
	"testing"
)

func variableMember(name string, variables ...string) Member {
	definitions := map[string]*VariableDef{}
	for _, variable := range variables {
		definitions[variable] = &VariableDef{Default: "x"}
	}

	return Member{Name: name, Manifest: &Manifest{Variables: definitions}}
}

func flagNames(flags []VariableFlag) []string {
	names := make([]string, len(flags))
	for index, flag := range flags {
		names[index] = flag.Preset + ":" + flag.Variable + "=" + flag.Flag
	}

	return names
}

func TestVariableFlagsKeepUniqueVariableName(t *testing.T) {
	t.Parallel()

	// Given
	members := []Member{variableMember("aws", "cluster_size"), variableMember("ubuntu")}

	// When
	flags := VariableFlags(members, "linux")

	// Then
	if got := flagNames(flags); !slices.Equal(got, []string{"aws:cluster_size=cluster-size"}) {
		t.Fatalf("flags = %q, want --cluster-size", got)
	}
}

func TestVariableFlagsPrefixCollidingVariables(t *testing.T) {
	t.Parallel()

	// Given
	members := []Member{
		variableMember("aws", "version", "region"),
		variableMember("monitoring", "version"),
	}

	// When
	flags := VariableFlags(members, "linux")

	// Then
	want := []string{
		"aws:region=region",
		"aws:version=aws.version",
		"monitoring:version=monitoring.version",
	}
	if got := flagNames(flags); !slices.Equal(got, want) {
		t.Fatalf("flags = %q, want %q", got, want)
	}
}

func TestVariableFlagsSkipVariableForAnotherPlatform(t *testing.T) {
	t.Parallel()

	// Given
	members := []Member{
		variableMember("local", "ports", "memory_mb"),
		variableMember("other", "memory_mb"),
	}
	members[0].Manifest.Variables["memory_mb"].Platforms = []string{"darwin"}

	// When
	flags := VariableFlags(members, "linux")

	// Then
	want := []string{"local:ports=ports", "other:memory_mb=memory-mb"}
	if got := flagNames(flags); !slices.Equal(got, want) {
		t.Fatalf("flags = %q, want %q", got, want)
	}
}
