// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type ResourceSpec map[string]ResourceDefinition

type Specification struct {
	definitions ResourceSpec
	platform    Platform
	parent      *Specification
}

func NewSpecification(definitions ResourceSpec, platform Platform) *Specification {
	return &Specification{definitions: definitions, platform: platform}
}

func (s *Specification) Lookup(resourceID string) (Descriptor, error) {
	definition, ok := s.definitions[resourceID]
	if !ok {
		if s.parent != nil {
			return s.parent.Lookup(resourceID)
		}

		return Descriptor{}, fmt.Errorf(
			"%w: unknown resource %q", ErrUnknownMember, resourceID,
		)
	}

	return definition.descriptor(s.platform.GOOS, s.platform.GOARCH)
}

func (s *Specification) List(prefix string) []string {
	ids := make([]string, 0, len(s.definitions))
	seen := map[string]struct{}{}
	for resourceID := range s.definitions {
		if strings.HasPrefix(resourceID, prefix) {
			ids = append(ids, resourceID)
			seen[resourceID] = struct{}{}
		}
	}
	if s.parent != nil {
		for _, resourceID := range s.parent.List(prefix) {
			if _, ok := seen[resourceID]; !ok {
				ids = append(ids, resourceID)
			}
		}
	}
	slices.Sort(ids)

	return ids
}

//nolint:golines // golines and tagalign disagree on struct tag alignment here; tagalign wins.
type ResourceDefinition struct {
	Extract  bool                    `json:"extract,omitempty" yaml:"extract,omitempty"`
	Embed    EmbedMode               `json:"embed,omitempty"   yaml:"embed,omitempty"`
	Artifact map[string]ArtifactSpec `json:"artifact"          yaml:"artifact"`
	// A non-empty pattern expands during generation and is omitted from resolved specs.
	Glob GlobPattern `json:"glob,omitempty" yaml:"glob,omitempty"`
}

// GlobPattern: pointer unmarshalling supports non-addressable map values.
//
//nolint:recvcheck
type GlobPattern string

// UnmarshalYAML rejects anything that is not a usable pattern here, where a
// declared value is still distinguishable from an absent one: YAML would
// otherwise decode a boolean as the literal pattern "true", and an empty
// pattern is indistinguishable from no glob at all once decoded.
func (g *GlobPattern) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag != "!!str" {
		return fmt.Errorf("glob must be a pattern string, got %q", node.Value)
	}
	if strings.TrimSpace(node.Value) == "" {
		return fmt.Errorf("glob must be a pattern, got %q", node.Value)
	}
	*g = GlobPattern(node.Value)

	return nil
}

// EmbedMode: pointer unmarshalling and value marshalling support non-addressable map values.
//
//nolint:recvcheck
type EmbedMode int

const (
	EmbedNever EmbedMode = iota
	EmbedDefault
	EmbedAlways
)

func embedModeFromValue(raw any) (EmbedMode, error) {
	switch value := raw.(type) {
	case bool:
		if value {
			return EmbedDefault, nil
		}

		return EmbedNever, nil
	case string:
		if value == "always" {
			return EmbedAlways, nil
		}
	default:
	}

	return EmbedNever, fmt.Errorf(
		"invalid embed value %#v: must be true, false, or %q", raw, "always",
	)
}

func (m *EmbedMode) UnmarshalYAML(node *yaml.Node) error {
	var raw any
	if err := node.Decode(&raw); err != nil {
		return err
	}
	mode, err := embedModeFromValue(raw)
	if err != nil {
		return err
	}
	*m = mode

	return nil
}

func (m EmbedMode) MarshalYAML() (any, error) {
	return m.embedValue()
}

func (m *EmbedMode) UnmarshalJSON(data []byte) error {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	mode, err := embedModeFromValue(raw)
	if err != nil {
		return err
	}
	*m = mode

	return nil
}

func (m EmbedMode) MarshalJSON() ([]byte, error) {
	value, err := m.embedValue()
	if err != nil {
		return nil, err
	}

	return json.Marshal(value)
}

func (m EmbedMode) embedValue() (any, error) {
	switch m {
	case EmbedNever:
		return false, nil
	case EmbedDefault:
		return true, nil
	case EmbedAlways:
		return "always", nil
	default:
		return nil, fmt.Errorf("invalid embed mode %d", m)
	}
}

type ArtifactSpec struct {
	URL    string `yaml:"url"`
	Ref    string `yaml:"ref,omitempty"`
	Sha256 string `yaml:"sha256,omitempty"`
	// The suffix selects the extractor even when the source is a bare directory.
	//nolint:tagliatelle // YAML schema uses snake_case field names.
	DownloadPath string `yaml:"download_path,omitempty"`
	Subpath      string `yaml:"subpath,omitempty"`
}

func (a ArtifactSpec) Locator() Locator {
	if strings.TrimSpace(a.Ref) != "" {
		return Locator{URL: a.URL, Ref: a.Ref}
	}
	rawURL, ref := splitGitRef(a.URL)

	return Locator{URL: rawURL, Ref: ref}
}

// Pinned reports whether the artifact names fixed content, which a reproducible
// build needs.
func (a ArtifactSpec) Pinned() bool {
	locator := a.Locator()
	switch {
	case strings.TrimSpace(a.Sha256) != "":
		return true
	case (&GitSource{}).Handles(locator):
		return isFullCommitSHA(locator.Ref)
	case (&DockerSource{}).Handles(locator):
		probe, err := (&DockerSource{}).Probe(context.Background(), locator)

		return err == nil && probe.Identity != ""
	default:
		return (FileSource{}).Handles(locator)
	}
}

const anyPlatformKey = "any"

func (d ResourceDefinition) Resolve(goos, goarch string) (ArtifactSpec, error) {
	key := platformKey(goos, goarch)
	artifact, ok := d.Artifact[key]
	if !ok {
		artifact, ok = d.Artifact[anyPlatformKey]
		if !ok {
			keys := make([]string, 0, len(d.Artifact))
			for candidate := range d.Artifact {
				keys = append(keys, candidate)
			}
			slices.Sort(keys)

			return ArtifactSpec{}, fmt.Errorf(
				"no artifact for platform %s in resource; available variants: %s",
				key,
				strings.Join(keys, ", "),
			)
		}
	}

	return artifact, nil
}

func (d ResourceDefinition) descriptor(goos, goarch string) (Descriptor, error) {
	artifact, err := d.Resolve(goos, goarch)
	if err != nil {
		return Descriptor{}, err
	}

	return artifact.Descriptor(d.Extract), nil
}

func (a ArtifactSpec) Descriptor(extract bool) Descriptor {
	return Descriptor{
		Locator:      a.Locator(),
		Sha256:       a.Sha256,
		Extract:      extract,
		Subpath:      a.Subpath,
		DownloadPath: a.DownloadPath,
	}
}

func platformKey(goos, goarch string) string {
	return goos + "/" + goarch
}

func ParseSpec(raw []byte) (ResourceSpec, error) {
	var spec ResourceSpec
	// Strict decoding: an unrecognized field is a typo the author needs to see,
	// not a directive to drop.
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&spec); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}

	for resourceID, def := range spec {
		if err := def.validate(resourceID); err != nil {
			return nil, err
		}
	}

	return spec, nil
}

func (d ResourceDefinition) validate(resourceID string) error {
	if len(d.Artifact) == 0 {
		return fmt.Errorf(
			"resource %q must define a platform-specific artifact",
			resourceID,
		)
	}

	keys := make([]string, 0, len(d.Artifact))
	for key := range d.Artifact {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		artifact := d.Artifact[key]
		if err := artifact.validate(resourceID, key); err != nil {
			return err
		}
		if key != anyPlatformKey && !strings.Contains(key, "/") {
			return fmt.Errorf(
				"resource %q uses invalid platform key %q; expected GOOS/GOARCH or %q",
				resourceID,
				key,
				anyPlatformKey,
			)
		}
	}

	return nil
}

func (a ArtifactSpec) validate(resourceID, variant string) error {
	if strings.TrimSpace(a.URL) == "" {
		return fmt.Errorf("resource %q artifact %q must define url", resourceID, variant)
	}
	if strings.TrimSpace(a.Sha256) == "" {
		return nil
	}
	var reason string
	switch locator := a.Locator(); {
	case (&GitSource{}).Handles(locator):
		reason = "for a git source (commit hash is used instead)"
	case (FileSource{}).Handles(locator):
		reason = "for a local source (the file's own state is used instead)"
	case (&DockerSource{}).Handles(locator):
		// The stored archive carries host metadata, so no file hash is stable.
		reason = "for a container image (pin it by digest in its reference instead)"
	default:
		return nil
	}

	return fmt.Errorf(
		"resource %q artifact %q must not define sha256 %s", resourceID, variant, reason,
	)
}
