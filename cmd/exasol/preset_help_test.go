// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/presets"
)

func namedSelection(names ...string) presetHelpSelection {
	selection := presetHelpSelection{}
	for _, name := range names {
		selection.Refs = append(selection.Refs, deploy.PresetRef{Name: name})
		selection.Labels = append(selection.Labels, name)
	}

	return selection
}

func TestSelectedPresetUseLine_ShowsSelectedPresetsInOrder(t *testing.T) {
	t.Parallel()

	// Given
	selection := namedSelection("aws", "ubuntu")

	// When
	useLine := selectedPresetUseLine("init", selection)

	// Then
	if useLine != "init aws ubuntu [preset name-or-path]..." {
		t.Fatalf("unexpected usage line: %q", useLine)
	}
}

func TestSelectedPresetUseLine_QuotesAnArgumentContainingSpaces(t *testing.T) {
	t.Parallel()

	// Given
	selection := presetHelpSelection{
		Refs:   []deploy.PresetRef{{Path: "/resolved/my preset"}},
		Labels: []string{"./my preset"},
	}

	// When
	useLine := selectedPresetUseLine("install", selection)

	// Then
	if useLine != `install "./my preset" [preset name-or-path]...` {
		t.Fatalf("unexpected usage line: %q", useLine)
	}
}

func TestSelectedPresetExamples_SuggestsACompatiblePreset(t *testing.T) {
	t.Parallel()

	// Given
	selection := namedSelection("aws")

	// When
	examples := selectedPresetExamples("install", selection, []string{"ubuntu"})

	// Then
	if examples != "  exasol install aws\n  exasol install aws ubuntu" {
		t.Fatalf("unexpected examples: %q", examples)
	}
}

func TestSelectedPresetExamples_OmitsThePairWithoutACompatiblePreset(t *testing.T) {
	t.Parallel()

	// Given
	selection := namedSelection("aws", "ubuntu")

	// When
	examples := selectedPresetExamples("init", selection, nil)

	// Then
	if examples != "  exasol init aws ubuntu" {
		t.Fatalf("unexpected examples: %q", examples)
	}
}

func TestRenderSelectedPresetHelp_DescribesEveryPresetInOrder(t *testing.T) {
	t.Parallel()

	// Given
	selection := presetHelpSelection{
		Refs:   []deploy.PresetRef{{Path: "/resolved/my-preset"}, {Name: "ubuntu"}},
		Labels: []string{"./my-preset", "ubuntu"},
	}
	manifests := []*presets.Manifest{
		{Description: "A preset of my own."},
		{Name: "Exasol on Ubuntu"},
	}

	// When
	rendered := renderSelectedPresetHelp(selection, manifests, nil)

	// Then
	first := strings.Index(rendered, "Preset `./my-preset`:\n\t  A preset of my own.")
	second := strings.Index(rendered, "Preset `ubuntu`:\n\n")
	if first < 0 || second < first {
		t.Fatalf("expected both presets in order:\n%q", rendered)
	}
	if strings.Contains(rendered, "/resolved") {
		t.Fatalf("expected no resolved path in rendered help:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Compatible presets: none") {
		t.Fatalf("expected no compatible presets:\n%s", rendered)
	}
}

func TestRequirementsMetNeedsEveryRequirement(t *testing.T) {
	t.Parallel()

	// Given
	manifest := &presets.Manifest{
		Compatibility: &presets.Compatibility{Requires: []string{"a", "b"}},
	}

	// When
	partial := requirementsMet(manifest, map[string]bool{"a": true})
	complete := requirementsMet(manifest, map[string]bool{"a": true, "b": true})
	none := requirementsMet(&presets.Manifest{}, map[string]bool{"a": true})

	// Then
	if partial || !complete || none {
		t.Fatalf("unexpected results: partial=%t complete=%t none=%t", partial, complete, none)
	}
}

// nolint: paralleltest
func TestPreparePresetHelpSelection_DoesNotScanWithoutAHelpRequest(t *testing.T) {
	// Do not run in parallel: this test reads and restores the package-level selection.
	t.Cleanup(func() { selectedPresetHelp = nil })
	selectedPresetHelp = nil

	// Given
	args := []string{"install", "local", "--deployment-dir", "/tmp/deployment"}

	// When
	// A context without a resource manager makes resolving a preset fail, so
	// reaching the resolver at all is what this test rules out.
	preparePresetHelpSelection(t.Context(), args)

	// Then
	if selectedPresetHelp != nil {
		t.Fatalf("expected no preset help selection, got %+v", selectedPresetHelp)
	}
}
