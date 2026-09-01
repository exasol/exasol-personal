// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package resource

import (
	"strings"
	"testing"
)

func TestParseSpec_FileSourceMayOmitChecksum(t *testing.T) {
	t.Parallel()

	raw := []byte(`
myresource:
  extract: false
  artifact:
    any:
      url: file:///tmp/does-not-need-to-exist-for-parsing
`)

	if _, err := ParseSpec(raw); err != nil {
		t.Fatalf("expected file:// artifact without a checksum to parse, got %v", err)
	}
}

func TestParseSpec_BareLocalPathMayOmitChecksum(t *testing.T) {
	t.Parallel()

	raw := []byte(`
myresource:
  extract: false
  artifact:
    any:
      url: ../relative/local/path
`)

	if _, err := ParseSpec(raw); err != nil {
		t.Fatalf("expected bare local path artifact without a checksum to parse, got %v", err)
	}
}

func TestParseSpec_RejectsAChecksumOnALocalSource(t *testing.T) {
	t.Parallel()

	// Given
	raw := []byte(`
myresource:
  extract: false
  artifact:
    any:
      url: file:///tmp/does-not-need-to-exist-for-parsing
      sha256: 2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae
`)

	// When
	_, err := ParseSpec(raw)

	// Then
	if err == nil || !strings.Contains(err.Error(), "must not define sha256") {
		t.Fatalf("expected a checksum on a local source to be rejected, got %v", err)
	}
}

func TestParseSpec_HTTPSourceStillRequiresChecksum(t *testing.T) {
	t.Parallel()

	raw := []byte(`
myresource:
  extract: false
  artifact:
    any:
      url: https://example.com/tool.tar.gz
`)

	_, err := ParseSpec(raw)
	if err == nil || !strings.Contains(err.Error(), "must define sha256") {
		t.Fatalf("expected missing sha256 error for an http source, got %v", err)
	}
}

func TestParseSpec_GitGlobTemplateStillRejectsAChecksum(t *testing.T) {
	t.Parallel()

	// Given
	raw := []byte(`
shared-modules:
  glob: "*"
  embed: true
  artifact:
    any:
      url: https://github.com/org/shared-modules.git
      subpath: "modules/*"
      sha256: deadbeef
`)

	// When
	_, err := ParseSpec(raw)

	// Then
	if err == nil || !strings.Contains(err.Error(), "must not define sha256") {
		t.Fatalf("expected a git-source checksum rejection, got %v", err)
	}
}

func TestParseSpec_DigestPinnedImageMayOmitChecksum(t *testing.T) {
	t.Parallel()

	// Given
	raw := []byte(`
nano:
  artifact:
    any:
      url: docker://docker.io/exasol/nano:1@sha256:` + strings.Repeat("a", 64) + `
      download_path: nano.tar
`)

	// When
	_, err := ParseSpec(raw)
	// Then
	if err != nil {
		t.Fatalf("expected a digest-pinned image to be accepted, got %v", err)
	}
}

func TestParseSpec_TagOnlyImageRequiresChecksum(t *testing.T) {
	t.Parallel()

	// Given
	raw := []byte(`
nano:
  artifact:
    any:
      url: docker://docker.io/exasol/nano:1
      download_path: nano.tar
`)

	// When
	_, err := ParseSpec(raw)

	// Then
	if err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("expected a tag-only image to require a checksum, got %v", err)
	}
}

func TestParseSpec_RejectsANonStringGlob(t *testing.T) {
	t.Parallel()

	// Given
	raw := []byte(`
presets:
  glob: true
  artifact:
    any:
      url: assets/presets
`)

	// When
	_, err := ParseSpec(raw)

	// Then
	if err == nil || !strings.Contains(err.Error(), "glob must be a pattern string") {
		t.Fatalf("expected a non-string glob to be rejected, got %v", err)
	}
}

func TestParseSpec_RejectsAnUnknownField(t *testing.T) {
	t.Parallel()

	// Given
	raw := []byte(`
tool:
  artifact:
    any:
      url: https://example.com/tool.tar.gz
      sha256: ` + strings.Repeat("a", 64) + `
      resource_path: tool
`)

	// When
	_, err := ParseSpec(raw)

	// Then
	if err == nil || !strings.Contains(err.Error(), "resource_path") {
		t.Fatalf("expected an unknown field to be named in the error, got %v", err)
	}
}

func TestParseSpec_RejectsAnEmptyGlobPattern(t *testing.T) {
	t.Parallel()

	for name, pattern := range map[string]string{"empty": `""`, "blank": `"   "`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			raw := []byte(`
presets:
  glob: ` + pattern + `
  artifact:
    any:
      url: assets/infrastructure
`)

			// When
			_, err := ParseSpec(raw)

			// Then
			if err == nil || !strings.Contains(err.Error(), "glob") {
				t.Fatalf("expected an empty glob pattern to be rejected, got %v", err)
			}
		})
	}
}
