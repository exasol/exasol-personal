// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package sidecar

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type Resolver interface {
	// Embedded documents and runtime entries answer this the same way, so a
	// selection resolves the same way whatever produced it.
	Entries() map[string]Entry
	Resolve(name, architecture string) (Entry, error)
}

// Catalogs resolves a name against its members in order, so entries assembled
// for one command take precedence over the launcher's embedded templates.
type Catalogs []Resolver

func LoadCatalog(data []byte) (*Catalog, error) {
	var catalog Catalog
	if err := decode(data, &catalog); err != nil {
		return nil, err
	}
	if catalog.Version != 1 || catalog.Sidecars == nil {
		return nil, errors.New("document: version must be 1 and sidecars must be present")
	}

	return NewCatalog(catalog.Sidecars)
}

// NewCatalog validates entries assembled at runtime against the same rules as
// an embedded catalog document.
func NewCatalog(entries map[string]Entry) (*Catalog, error) {
	catalog := Catalog{Version: 1, Sidecars: map[string]Entry{}}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		entry := entries[name].Clone()
		location := "sidecars." + name
		definition, err := entry.named(name, location+".")
		if err != nil {
			return nil, err
		}
		entry.Definition = definition
		if err := entry.validateMetadata(location); err != nil {
			return nil, err
		}
		if err := entry.validate(location + "."); err != nil {
			return nil, err
		}
		entry.Container = entry.Container.Defaults()
		catalog.Sidecars[name] = entry
	}

	return &catalog, nil
}

func (entry Entry) validateMetadata(location string) error {
	if entry.Enabled != nil {
		return fmt.Errorf("%s.enabled: only a deployment's saved entry is enabled", location)
	}
	if strings.TrimSpace(entry.Description) == "" || len(entry.Architectures) == 0 {
		return fmt.Errorf("%s: description and architectures are required", location)
	}
	for _, arch := range entry.Architectures {
		if arch != "amd64" && arch != "arm64" {
			return fmt.Errorf("%s.architectures: unsupported architecture %q", location, arch)
		}
	}

	return nil
}

func (catalog *Catalog) Entries() map[string]Entry { return catalog.Sidecars }

func (catalog *Catalog) Resolve(name, architecture string) (Entry, error) {
	return resolveEntry(catalog.Sidecars, name, architecture)
}

func (catalogs Catalogs) Entries() map[string]Entry {
	entries := map[string]Entry{}
	for _, catalog := range slices.Backward(catalogs) {
		maps.Copy(entries, catalog.Entries())
	}

	return entries
}

func (catalogs Catalogs) Resolve(name, architecture string) (Entry, error) {
	// Precedence is per name and architecture, so an earlier catalog that
	// carries the name for other architectures does not shadow a later one.
	for _, catalog := range catalogs {
		if entry, err := catalog.Resolve(name, architecture); err == nil {
			return entry, nil
		}
	}
	// No member supplies it, so report the choices all of them offer together.
	return resolveEntry(catalogs.Entries(), name, architecture)
}

func resolveEntry(entries map[string]Entry, name, architecture string) (Entry, error) {
	entry, exists := entries[name]
	if exists && slices.Contains(entry.Architectures, architecture) {
		// Callers may edit a selected template without changing subsequent selections.
		return entry.Clone(), nil
	}
	choices := make([]string, 0, len(entries))
	for key, candidate := range entries {
		if slices.Contains(candidate.Architectures, architecture) {
			choices = append(choices, key)
		}
	}
	slices.Sort(choices)

	if !exists {
		return Entry{}, fmt.Errorf("sidecar %q is not in the catalog; supported choices: %s",
			name, strings.Join(choices, ", "))
	}

	return Entry{}, fmt.Errorf("sidecar %q is not available for %s; supported choices: %s",
		name, architecture, strings.Join(choices, ", "))
}
