// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"maps"
	"slices"
	"strings"
)

// VariableFlag is the CLI flag of one preset's variable.
type VariableFlag struct {
	Preset     string
	Variable   string
	Flag       string
	Definition *VariableDef
}

// VariableFlags names the flag of every variable the members declare for the
// platform, in member order. A variable declared by more than one member is prefixed with
// the member's name and a dot, which keeps the prefix apart from the variable
// name since `_` already becomes `-`.
func VariableFlags(members []Member, platform string) []VariableFlag {
	declarations := map[string]int{}
	for _, member := range members {
		for name, definition := range member.Manifest.Variables {
			if definition.AppliesTo(platform) {
				declarations[name]++
			}
		}
	}

	var flags []VariableFlag
	for _, member := range members {
		for _, name := range slices.Sorted(maps.Keys(member.Manifest.Variables)) {
			if !member.Manifest.Variables[name].AppliesTo(platform) {
				continue
			}
			flag := strings.ReplaceAll(name, "_", "-")
			if declarations[name] > 1 {
				flag = member.Name + "." + flag
			}
			flags = append(flags, VariableFlag{
				Preset:     member.Name,
				Variable:   name,
				Flag:       flag,
				Definition: member.Manifest.Variables[name],
			})
		}
	}

	return flags
}
