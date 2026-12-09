// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/presets"
)

func TestPresetCatalogListsEveryEmbeddedPreset(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t)

	// When
	catalog := GetPresetCatalog(ctx)

	// Then
	ids := make([]string, 0, len(catalog.Presets))
	for _, preset := range catalog.Presets {
		ids = append(ids, preset.ID)
	}
	embedded := presets.ListEmbeddedPresets(ctx)
	slices.Sort(embedded)
	if !slices.Equal(ids, embedded) {
		t.Fatalf("expected presets %v, got %v", embedded, ids)
	}
}

func TestRenderPresetListTextShowsCompatibilityMatrix(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t)
	var buf bytes.Buffer

	// When
	err := renderPresetListText(ctx, &buf, GetPresetCatalog(ctx))
	// Then
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"Presets:", "  ubuntu - ", "Compatibility matrix"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("expected %q in output, got:\n%s", want, buf.String())
		}
	}
}

func TestRenderPresetListJSON_ValidJSON(t *testing.T) {
	t.Parallel()

	// Given
	catalog := GetPresetCatalog(testResolverContext(t))
	var buf bytes.Buffer

	// When
	if err := renderPresetListJSON(&buf, catalog); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Then
	var decoded PresetCatalog
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("expected valid json, got error: %v\njson: %s", err, buf.String())
	}
	if len(decoded.Presets) != len(catalog.Presets) {
		t.Fatalf(
			"unexpected decoded length: got %d expected %d",
			len(decoded.Presets),
			len(catalog.Presets),
		)
	}
}
