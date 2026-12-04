// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

var ErrUnmetRequirement = errors.New("unmet preset requirement")

// Compatibility declares directional preset-composition metadata.
//
// Infrastructure presets use Provides, installation presets use Requires.
type Compatibility struct {
	Provides []string `yaml:"provides,omitempty"`
	Requires []string `yaml:"requires,omitempty"`
}

func normalizedCapabilities(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))

	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}

		seen[value] = struct{}{}
		result = append(result, value)
	}

	slices.Sort(result)

	return result
}

// CheckCompatibility requires every member's requirements to be provided by
// the other members of the deployment.
func CheckCompatibility(members []Member) error {
	for index, member := range members {
		if member.Manifest.Compatibility == nil {
			continue
		}

		provided := map[string]bool{}
		for other, candidate := range members {
			if other == index || candidate.Manifest.Compatibility == nil {
				continue
			}
			provides := candidate.Manifest.Compatibility.Provides
			for _, capability := range normalizedCapabilities(provides) {
				provided[capability] = true
			}
		}

		for _, required := range normalizedCapabilities(member.Manifest.Compatibility.Requires) {
			if !provided[required] {
				return fmt.Errorf(
					"%w: preset %q requires %q, which no other preset of the deployment provides",
					ErrUnmetRequirement, member.Name, required,
				)
			}
		}
	}

	return nil
}
