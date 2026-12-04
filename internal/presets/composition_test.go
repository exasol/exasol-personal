// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/resource"
)

// presetTree creates one preset directory per name, each declaring the given
// dependencies, and a resolver context that resolves every name to its
// directory.
func presetTree(
	t *testing.T, dependencies map[string][]string,
) (context.Context, map[string]Member) {
	t.Helper()

	root := t.TempDir()
	spec := resource.ResourceSpec{}
	members := map[string]Member{}
	for name, declared := range dependencies {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("create preset: %v", err)
		}
		spec[name] = resource.ResourceDefinition{Artifact: map[string]resource.ArtifactSpec{
			"any": {URL: "file://" + dir},
		}}
		members[name] = Member{Name: name, Dir: dir, Manifest: &Manifest{Dependencies: declared}}
		writeManifest(t, dir, declared)
	}

	return testResolverContext(t, spec), members
}

func writeManifest(t *testing.T, dir string, dependencies []string) {
	t.Helper()

	content := "dependencies: [" + strings.Join(dependencies, ", ") + "]\n"
	if err := os.WriteFile(
		filepath.Join(dir, ManifestFilename),
		[]byte(content),
		0o600,
	); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

func memberNames(members []Member) []string {
	names := make([]string, len(members))
	for index, member := range members {
		names[index] = member.Name
	}

	return names
}

func TestExpandDependenciesInsertsDependencyBeforeDependent(t *testing.T) {
	t.Parallel()

	// Given
	ctx, members := presetTree(t, map[string][]string{"a": nil, "b": {"a"}, "c": nil})

	// When
	expanded, err := ExpandDependencies(ctx, []Member{members["c"], members["b"]})

	// Then
	if err != nil || !slices.Equal(memberNames(expanded), []string{"c", "a", "b"}) {
		t.Fatalf("expanded = %q, %v; want [c a b]", memberNames(expanded), err)
	}
}

func TestExpandDependenciesKeepsFirstPosition(t *testing.T) {
	t.Parallel()

	// Given
	ctx, members := presetTree(t, map[string][]string{"a": nil, "b": {"a"}, "c": {"a"}})

	// When
	expanded, err := ExpandDependencies(ctx, []Member{members["b"], members["c"]})

	// Then
	if err != nil || !slices.Equal(memberNames(expanded), []string{"a", "b", "c"}) {
		t.Fatalf("expanded = %q, %v; want [a b c]", memberNames(expanded), err)
	}
}

func TestExpandDependenciesFailsOnCycle(t *testing.T) {
	t.Parallel()

	// Given
	ctx, members := presetTree(t, map[string][]string{"a": {"b"}, "b": {"a"}})

	// When
	_, err := ExpandDependencies(ctx, []Member{members["a"]})

	// Then
	if !errors.Is(err, ErrDependencyCycle) || !strings.Contains(err.Error(), "a -> b -> a") {
		t.Fatalf("error = %v, want a cycle naming a and b", err)
	}
}

func TestExpandDependenciesRequiresDirectory(t *testing.T) {
	t.Parallel()

	// Given
	file := filepath.Join(t.TempDir(), "network.tf")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	ctx := testResolverContext(t, resource.ResourceSpec{
		"network": {Artifact: map[string]resource.ArtifactSpec{"any": {URL: "file://" + file}}},
	})
	dependent := Member{
		Name: "app", Dir: t.TempDir(), Manifest: &Manifest{Dependencies: []string{"network"}},
	}

	// When
	_, err := ExpandDependencies(ctx, []Member{dependent})

	// Then
	if !errors.Is(err, ErrDependencyNotDirectory) || !strings.Contains(err.Error(), `"network"`) {
		t.Fatalf("error = %v, want one naming the dependency", err)
	}
}

func TestExpandDependenciesResolvesThroughDependentResources(t *testing.T) {
	t.Parallel()

	// Given
	ctx, members := presetTree(t, map[string][]string{"lib": nil, "app": {"lib"}})
	override := filepath.Join(members["app"].Dir, "own-lib")
	if err := os.MkdirAll(override, 0o750); err != nil {
		t.Fatalf("create override: %v", err)
	}
	writePresetSpec(t, members["app"].Dir, "lib:\n  artifact:\n    any:\n      url: ./own-lib\n")

	// When
	expanded, err := ExpandDependencies(ctx, []Member{members["app"]})

	// Then
	if err != nil || len(expanded) != 2 || expanded[0].Dir != override {
		t.Fatalf("expanded = %+v, %v; want lib from %s", expanded, err, override)
	}
}

func TestExpandDependenciesFailsOnDuplicateSelection(t *testing.T) {
	t.Parallel()

	// Given
	ctx, members := presetTree(t, map[string][]string{"a": nil})

	// When
	_, err := ExpandDependencies(ctx, []Member{members["a"], members["a"]})

	// Then
	if !errors.Is(err, ErrDuplicatePresetName) {
		t.Fatalf("error = %v, want %v", err, ErrDuplicatePresetName)
	}
}

func defaultsResolver() func(string) (Member, error) {
	return func(name string) (Member, error) {
		return Member{Name: name, Manifest: &Manifest{}}, nil
	}
}

func TestWithDefaultsCompletesSinglePreset(t *testing.T) {
	t.Parallel()

	// Given
	selected := []Member{{Name: "a", Manifest: &Manifest{Defaults: []string{"b"}}}}

	// When
	members, err := WithDefaults(selected, defaultsResolver())

	// Then
	if err != nil || !slices.Equal(memberNames(members), []string{"a", "b"}) {
		t.Fatalf("members = %q, %v; want a, b", memberNames(members), err)
	}
}

func TestWithDefaultsKeepsSeveralSelectedPresets(t *testing.T) {
	t.Parallel()

	// Given
	selected := []Member{
		{Name: "a", Manifest: &Manifest{Defaults: []string{"b"}}},
		{Name: "c", Manifest: &Manifest{}},
	}

	// When
	members, err := WithDefaults(selected, defaultsResolver())

	// Then
	if err != nil || !slices.Equal(memberNames(members), []string{"a", "c"}) {
		t.Fatalf("members = %q, %v; want a, c", memberNames(members), err)
	}
}
