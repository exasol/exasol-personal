// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"errors"
	"strings"
	"testing"
)

func compatibilityMember(name string, provides, requires []string) Member {
	return Member{Name: name, Manifest: &Manifest{
		Compatibility: &Compatibility{Provides: provides, Requires: requires},
	}}
}

func TestCheckCompatibilityAcceptsRequirementProvidedByAnotherPreset(t *testing.T) {
	t.Parallel()

	// Given
	members := []Member{
		compatibilityMember("aws", []string{"ubuntu"}, nil),
		compatibilityMember("ubuntu", nil, []string{"ubuntu"}),
	}

	// When
	err := CheckCompatibility(members)
	// Then
	if err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestCheckCompatibilityNamesUnmetRequirement(t *testing.T) {
	t.Parallel()

	// Given
	members := []Member{
		compatibilityMember("local", []string{"local"}, nil),
		compatibilityMember("ubuntu", []string{"ubuntu"}, []string{"ubuntu"}),
	}

	// When
	err := CheckCompatibility(members)

	// Then
	if !errors.Is(err, ErrUnmetRequirement) ||
		!strings.Contains(err.Error(), `preset "ubuntu" requires "ubuntu"`) {
		t.Fatalf("error = %v, want one naming the preset and requirement", err)
	}
}
