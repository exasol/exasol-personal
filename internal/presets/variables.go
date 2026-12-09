// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// VariableDef describes a preset variable.
//
// Type is intentionally small (string/bool/number) to keep CLI parsing and JSON
// materialization straightforward.
type VariableDef struct {
	Description string `yaml:"description"`
	Type        string `yaml:"type"`
	Default     any    `yaml:"default"`
	// Platforms holds `runtime.GOOS` values. Empty means every platform.
	Platforms []string `yaml:"platforms,omitempty"`
}

func (d *VariableDef) AppliesTo(platform string) bool {
	return len(d.Platforms) == 0 || slices.Contains(d.Platforms, platform)
}

var ErrInvalidVariable = errors.New("invalid variable")

// DefaultScalar returns the default value and ensures it is a scalar type suitable for
// CLI flags and JSON materialization.
//
// Design decision: variables intentionally support only primitive scalars.
func (d *VariableDef) DefaultScalar() (any, error) {
	if d == nil {
		return nil, fmt.Errorf("%w: nil definition", ErrInvalidVariable)
	}
	if d.Default == nil {
		return nil, fmt.Errorf("%w: missing default", ErrInvalidVariable)
	}

	switch d.Default.(type) {
	case string, bool, int, int64, float64:
		return d.Default, nil
	default:
		return nil, fmt.Errorf(
			"%w: unsupported default type %T (only string/bool/number allowed)",
			ErrInvalidVariable,
			d.Default,
		)
	}
}

// EffectiveType returns the variable type used for CLI parsing.
//
// If the manifest provides an explicit type, we use it (and validate it's one of the
// supported primitives). Otherwise we infer the type from the YAML default value.
func (d *VariableDef) EffectiveType() (string, error) {
	if d == nil {
		return "", fmt.Errorf("%w: nil definition", ErrInvalidVariable)
	}
	if t := strings.TrimSpace(d.Type); t != "" {
		switch t {
		case "string", "bool", "number":
			return t, nil
		default:
			return "", fmt.Errorf("%w: unsupported type %q", ErrInvalidVariable, t)
		}
	}

	def, err := d.DefaultScalar()
	if err != nil {
		return "", err
	}
	switch def.(type) {
	case bool:
		return "bool", nil
	case int, int64, float64:
		return "number", nil
	case string:
		return "string", nil
	default:
		// DefaultScalar should have filtered this already.
		return "", fmt.Errorf("%w: cannot infer type from %T", ErrInvalidVariable, def)
	}
}
