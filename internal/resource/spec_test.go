// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package resource

import (
	"strings"
	"testing"
)

func TestParseSpec_ArtifactMayOmitChecksum(t *testing.T) {
	t.Parallel()

	for _, url := range []string{
		"file:///tmp/does-not-need-to-exist-for-parsing",
		"../relative/local/path",
		"https://example.com/tool.tar.gz",
		"docker://docker.io/exasol/nano:1",
		"docker://docker.io/exasol/nano:1@sha256:" + strings.Repeat("a", 64),
	} {
		// Given
		raw := []byte("myresource:\n  artifact:\n    any:\n      url: " + url + "\n")

		// When
		_, err := ParseSpec(raw)
		// Then
		if err != nil {
			t.Errorf("expected %s without a checksum to parse, got %v", url, err)
		}
	}
}

func TestParseSpec_Rejects(t *testing.T) {
	t.Parallel()

	checksum := "\n      sha256: " + strings.Repeat("a", 64)
	tests := []struct {
		name, artifact, glob, wantErr string
	}{
		{
			"checksum on a container image", "url: docker://docker.io/exasol/nano:1" + checksum,
			"", "pin it by digest",
		},
		{
			"checksum on a local source", "url: file:///tmp/any" + checksum,
			"", "must not define sha256",
		},
		{
			"checksum on a git glob template",
			"url: https://github.com/org/shared.git\n      subpath: \"modules/*\"" + checksum,
			`"*"`, "must not define sha256",
		},
		{"non-string glob", "url: assets/presets", "true", "glob must be a pattern string"},
		{"empty glob", "url: assets/presets", `""`, "glob must be a pattern"},
		{"blank glob", "url: assets/presets", `"   "`, "glob must be a pattern"},
		{
			"unknown field", "url: https://example.com/tool.tar.gz\n      resource_path: tool",
			"", "resource_path",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			// Given
			raw := "tool:\n"
			if test.glob != "" {
				raw += "  glob: " + test.glob + "\n"
			}
			raw += "  artifact:\n    any:\n      " + test.artifact + "\n"

			// When
			_, err := ParseSpec([]byte(raw))

			// Then
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("expected an error containing %q, got %v", test.wantErr, err)
			}
		})
	}
}
