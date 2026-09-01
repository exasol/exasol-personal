// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/approval"
	"github.com/exasol/exasol-personal/internal/presets"
)

func TestLooksLikePathPresetArg(t *testing.T) {
	t.Parallel()

	cases := []struct {
		arg      string
		wantPath bool
	}{
		{"aws", false},
		{"ubuntu", false},
		{"my-preset", false},
		{"./local", true},
		{"/abs/path", true},
		{"~/home", true},
		{`C:\Windows\path`, true},
		{"file:///path", true},
		{"git+https://example.com/repo", true},
		{"git@github.com:repo.git", true},
	}
	for _, tc := range cases {
		got := looksLikePathPresetArg(tc.arg)
		if got != tc.wantPath {
			t.Errorf("looksLikePathPresetArg(%q) = %v, want %v", tc.arg, got, tc.wantPath)
		}
	}
}

//nolint:paralleltest // t.Chdir changes process state.
func TestResolvePresetRefMatchesKnownNamesBeforeLocations(t *testing.T) {
	// Given
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, "aws"), 0o700); err != nil {
		t.Fatalf("create same-named local directory: %v", err)
	}
	t.Chdir(cwd)
	ctx := testResolverContext(t)

	// When
	ref, err := resolvePresetRef(ctx, "aws", presets.PresetTypeInfrastructure)
	// Then
	if err != nil {
		t.Fatalf("resolve known preset: %v", err)
	}
	if ref.Name != "aws" || ref.Path != "" {
		t.Fatalf("expected embedded aws preset, got %#v", ref)
	}
}

func TestResolvePresetRefListsKnownNamesForUnknownPlainName(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t)

	// When
	_, err := resolvePresetRef(ctx, "unknown", presets.PresetTypeInfrastructure)

	// Then
	if err == nil || !strings.Contains(err.Error(), "unknown") ||
		!strings.Contains(err.Error(), "aws") {
		t.Fatalf("expected descriptive unknown-preset error, got %v", err)
	}
}

// A run with no terminal proceeds without asking, so an unattended caller is
// never blocked on a prompt nobody can answer. Only a reachable user can
// decline.
func TestConfirmActionPerApprovalMode(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		mode         approval.Mode
		answer       bool
		expectAsked  bool
		expectGo     bool
		expectErrMsg string
	}{
		"pre-approved does not ask": {
			mode: approval.ModeApprove, expectGo: true,
		},
		"reachable user accepts": {
			mode: approval.ModePrompt, answer: true, expectAsked: true, expectGo: true,
		},
		"reachable user declines without an error": {
			mode: approval.ModePrompt, answer: false, expectAsked: true,
		},
		"no terminal proceeds without asking": {
			mode: approval.ModeNonInteractive, expectGo: true,
		},
		"unrecognised mode is an error": {
			mode: approval.Mode("bogus"), expectErrMsg: "unrecognised approval mode",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			asked := false
			ask := func() bool {
				asked = true

				return testCase.answer
			}

			// When
			proceed, err := confirmAction(testCase.mode, ask)

			// Then
			if testCase.expectErrMsg == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatalf("expected an error mentioning %q", testCase.expectErrMsg)
				}
				if !strings.Contains(err.Error(), testCase.expectErrMsg) {
					t.Fatalf("expected %q in error, got %v", testCase.expectErrMsg, err)
				}
			}
			if proceed != testCase.expectGo {
				t.Errorf("expected proceed=%v, got %v", testCase.expectGo, proceed)
			}
			if asked != testCase.expectAsked {
				t.Errorf("expected asked=%v, got %v", testCase.expectAsked, asked)
			}
		})
	}
}
