// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/exasol/exasol-personal/internal/resource"
	"gopkg.in/yaml.v3"
)

const ManifestFilename = "preset.yaml"

// Manifest is a preset's `preset.yaml`. Every field is optional, so a
// dependency can be plain content.
type Manifest struct {
	Name          string                  `yaml:"name"`
	Description   string                  `yaml:"description"`
	Compatibility *Compatibility          `yaml:"compatibility,omitempty"`
	Variables     map[string]*VariableDef `yaml:"variables,omitempty"`
	Dependencies  []string                `yaml:"dependencies,omitempty"`
	Defaults      []string                `yaml:"defaults,omitempty"`
	// DatabaseConnection describes how clients reach the database nodes the
	// preset installs.
	DatabaseConnection DatabaseConnection `yaml:"databaseConnection,omitempty"`
}

type DatabaseConnection struct {
	AllowAllNodes bool `yaml:"allowAllNodes,omitempty"`
}

// ReadManifest reads the manifest of the preset in dir. A preset without a
// manifest has an empty one.
func ReadManifest(dir string) (*Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFilename))
	if errors.Is(err, os.ErrNotExist) {
		return &Manifest{}, nil
	}
	if err != nil {
		return nil, err
	}

	var manifest Manifest
	if err := yaml.NewDecoder(bytes.NewReader(raw)).Decode(&manifest); err != nil {
		return nil, fmt.Errorf("parse %s in %q: %w", ManifestFilename, dir, err)
	}
	for name, variable := range manifest.Variables {
		if _, err := variable.EffectiveType(); err != nil {
			return nil, fmt.Errorf("variable %q in %q: %w", name, dir, err)
		}
		for _, platform := range variable.Platforms {
			if !slices.Contains(platforms, platform) {
				return nil, fmt.Errorf("variable %q in %q: %w %q, want one of %s",
					name, dir, ErrUnknownPlatform, platform, strings.Join(platforms, ", "))
			}
		}
	}

	return &manifest, nil
}

var (
	ErrInvalidPresetName   = errors.New("invalid preset name")
	ErrDuplicatePresetName = errors.New("duplicate preset name")
	ErrUnknownPlatform     = errors.New("unknown platform")

	platforms = []string{"darwin", "linux", "windows"}

	presetNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	archiveSuffixes   = []string{".tar.gz", ".tgz", ".zip"}
)

// NameFromLocation names a preset selected by location: the last segment of
// its subpath, or else the last segment of its path without `.git`, an archive
// extension or a ref.
func NameFromLocation(location string) (string, error) {
	descriptor := resource.ParseURI(location)
	if subpath := lastSegment(descriptor.Subpath); subpath != "" {
		return validName(subpath, location)
	}

	path := strings.TrimPrefix(descriptor.Locator.URL, resource.FileURLScheme)
	if _, afterScheme, remote := strings.Cut(path, "://"); remote {
		_, path, _ = strings.Cut(afterScheme, "/")
	}
	name := lastSegment(path)
	if before, _, found := strings.Cut(name, "@"); found && !isLocal(descriptor) {
		name = before
	}
	name = strings.TrimSuffix(name, ".git")
	for _, suffix := range archiveSuffixes {
		name = strings.TrimSuffix(name, suffix)
	}

	return validName(name, location)
}

// ValidateName checks that a built-in or dependency name can name a preset
// directory. Resource names may group members with `/`.
func ValidateName(name string) error {
	for segment := range strings.SplitSeq(name, "/") {
		if !presetNamePattern.MatchString(segment) {
			return fmt.Errorf("%w %q", ErrInvalidPresetName, name)
		}
	}

	return nil
}

// CheckUniqueNames fails on the first name that appears twice.
func CheckUniqueNames(names []string) error {
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if _, duplicate := seen[name]; duplicate {
			return fmt.Errorf("%w %q: rename one of the presets", ErrDuplicatePresetName, name)
		}
		seen[name] = struct{}{}
	}

	return nil
}

func validName(name, location string) (string, error) {
	if !presetNamePattern.MatchString(name) {
		return "", fmt.Errorf("%w: cannot derive a name from %q", ErrInvalidPresetName, location)
	}

	return name, nil
}

func lastSegment(path string) string {
	segments := strings.FieldsFunc(path, func(r rune) bool {
		return r == '/' || r == '\\' || r == ':'
	})
	if len(segments) == 0 {
		return ""
	}

	return segments[len(segments)-1]
}

func isLocal(descriptor resource.Descriptor) bool {
	return (resource.FileSource{}).Handles(descriptor.Locator)
}
