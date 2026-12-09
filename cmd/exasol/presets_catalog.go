// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"sync"
)

// Preset describes a preset for help output.
//
// ID is the value used on the command line (e.g. `exasol init <id>`).
// Name/Description come from the preset manifest.
type Preset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type PresetCatalog struct {
	Presets []Preset `json:"presets"`
}

var (
	presetCatalogOnce sync.Once
	presetCatalog     PresetCatalog
)

func GetPresetCatalog(ctx context.Context) PresetCatalog {
	presetCatalogOnce.Do(func() {
		names, manifests := readEmbeddedManifests(ctx)
		presetCatalog.Presets = make([]Preset, 0, len(names))
		for _, name := range names {
			presetCatalog.Presets = append(presetCatalog.Presets, Preset{
				ID:          name,
				Name:        manifests[name].Name,
				Description: manifests[name].Description,
			})
		}
	})

	return presetCatalog
}
