// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//nolint:paralleltest // These tests intentionally exercise Cobra's global rootCmd.
package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/exasol/exasol-personal/internal/launcherpaths"
	"github.com/exasol/exasol-personal/internal/presets"
)

// WARNING: Keep the tests in this file sequential.
//
// The preregistration helpers call rootCmd.Find before Cobra's real Parse step.
// Cobra's Find is not read-only: it merges persistent flags and mutates internal
// command flag structures. Running these tests with t.Parallel() races on the
// package-global rootCmd under `go test -race` (and therefore `task tests-unit`).
//
// If these tests ever need parallelism, first stop sharing rootCmd by building a
// fresh command tree per test or by extracting preregistration command discovery
// behind an interface that can be tested without Cobra's global command state.

func TestScanPresetSelectionWithoutPresetArgument(t *testing.T) {
	// When
	selected, err := scanPresetSelection(testResolverContext(t), []string{"init"})

	// Then
	if err == nil || selected != nil {
		t.Fatalf("expected no preset selection, got %#v and %v", selected, err)
	}
}

func TestScanPresetSelectionPositionalPath(t *testing.T) {
	// Given
	presetDir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(presetDir, presets.ManifestFilename), []byte("name: Test\n"), 0o600,
	); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	// When
	selected, err := scanPresetSelection(testResolverContext(t), []string{"init", presetDir})

	// Then
	if err != nil || len(selected) != 1 {
		t.Fatalf("unexpected selection %#v: %v", selected, err)
	}
	if selected[0].Path == "" || selected[0].Name != "" {
		t.Fatalf("expected resolved path, got: %#v", selected[0])
	}
}

func TestScanPresetSelectionSkipsFlagsAndKeepsOrder(t *testing.T) {
	for _, flag := range []string{"--verbose", "-v", "--no-launcher-version-check"} {
		t.Run(flag, func(t *testing.T) {
			// Given
			args := []string{
				"--log-level", "debug", "install", flag,
				"--deployment-dir", "./deploy", "aws", "ubuntu", "--help",
			}

			// When
			selected, err := scanPresetSelection(testResolverContext(t), args)

			// Then
			if err != nil || len(selected) != 2 {
				t.Fatalf("unexpected selection %#v: %v", selected, err)
			}
			if selected[0].Name != "aws" || selected[1].Name != "ubuntu" {
				t.Fatalf("unexpected selection order: %#v", selected)
			}
		})
	}
}

func TestScanPresetSelectionBooleanFlagWithoutPreset(t *testing.T) {
	// Given
	args := []string{"install", "--verbose", "--help"}

	// When
	selected, err := scanPresetSelection(testResolverContext(t), args)

	// Then
	if err == nil || selected != nil {
		t.Fatalf("expected missing preset, got %#v and %v", selected, err)
	}
}

func TestPreregisteredCommandDetectsConfigSet(t *testing.T) {
	if !preregisteredCommandIs([]string{"config", "set", "--cluster-size", "3"}, configSetCmd) {
		t.Fatal("expected config set command")
	}
}

func TestDeploymentDirFromRawArgs_SeparateFlagValue(t *testing.T) {
	deploymentDir := filepath.Join(t.TempDir(), "deployment")
	deployment, err := deploymentDirFromRawArgs([]string{
		"config",
		"set",
		"--deployment-dir",
		deploymentDir,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if deployment.Root() != deploymentDir {
		t.Fatalf("expected deployment dir %q, got %q", deploymentDir, deployment.Root())
	}
}

func TestDeploymentDirFromRawArgs_EqualsFlagValue(t *testing.T) {
	deploymentDir := filepath.Join(t.TempDir(), "deployment")
	deployment, err := deploymentDirFromRawArgs([]string{
		"config",
		"set",
		"--deployment-dir=" + deploymentDir,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if deployment.Root() != deploymentDir {
		t.Fatalf("expected deployment dir %q, got %q", deploymentDir, deployment.Root())
	}
}

func TestDeploymentDirFromRawArgs_DeploymentFlag(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	deployment, err := deploymentDirFromRawArgs([]string{
		"config",
		"set",
		"--deployment",
		"staging",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	deploymentsRoot, err := launcherpaths.DeploymentsRootPath()
	if err != nil {
		t.Fatalf("failed to resolve deployments root: %v", err)
	}
	expected := filepath.Join(deploymentsRoot, "staging")
	if deployment.Root() != expected {
		t.Fatalf("expected deployment dir %q, got %q", expected, deployment.Root())
	}
}

func TestDeploymentDirFromRawArgs_DeploymentShorthandFlag(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	deployment, err := deploymentDirFromRawArgs([]string{
		"config",
		"set",
		"-d",
		"staging",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	deploymentsRoot, err := launcherpaths.DeploymentsRootPath()
	if err != nil {
		t.Fatalf("failed to resolve deployments root: %v", err)
	}
	expected := filepath.Join(deploymentsRoot, "staging")
	if deployment.Root() != expected {
		t.Fatalf("expected deployment dir %q, got %q", expected, deployment.Root())
	}
}

//nolint:paralleltest // t.Chdir and t.Setenv change process state.
func TestResolveDeploymentDirAndDeploymentDirFromRawArgs_AgreeOnSameInputs(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	setTestHome(t, home)
	t.Chdir(cwd)

	testCases := []struct {
		name           string
		deploymentDir  string
		deploymentName string
	}{
		{name: "explicit deployment-dir", deploymentDir: filepath.Join(t.TempDir(), "explicit")},
		{name: "explicit name", deploymentName: "staging"},
		{name: "neither flag falls back to default", deploymentDir: "", deploymentName: ""},
	}

	for _, testCase := range testCases {
		args := []string{"config", "set"}
		if testCase.deploymentDir != "" {
			args = append(args, "--deployment-dir", testCase.deploymentDir)
		}
		if testCase.deploymentName != "" {
			args = append(args, "--deployment", testCase.deploymentName)
		}

		cmd, state := commandWithDeploymentSelection(
			t, testCase.deploymentDir, testCase.deploymentName,
		)

		fromCommand, _, err := resolveDeploymentDir(cmd, state)
		if err != nil {
			t.Fatalf("[%s] resolveDeploymentDir failed: %v", testCase.name, err)
		}

		fromRawArgs, err := deploymentDirFromRawArgs(args)
		if err != nil {
			t.Fatalf("[%s] deploymentDirFromRawArgs failed: %v", testCase.name, err)
		}

		if fromCommand.Root() != fromRawArgs.Root() {
			t.Fatalf(
				"[%s] resolveDeploymentDir and deploymentDirFromRawArgs disagree: %q vs %q",
				testCase.name, fromCommand.Root(), fromRawArgs.Root(),
			)
		}
	}
}

//nolint:paralleltest // t.Chdir and t.Setenv change process state.
func TestResolveDeploymentDirAndRawArgs_SelectKeptLegacyPaths(t *testing.T) {
	// Given: named and default deployments kept at the legacy root.
	setTestHome(t, t.TempDir())
	t.Chdir(t.TempDir())
	legacyRoot, err := launcherpaths.LegacyDeploymentsRootPath()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"staging", "default"} {
		mkdirTest(t, filepath.Join(legacyRoot, name))
	}

	for _, testCase := range []struct {
		name           string
		deploymentName string
		args           []string
	}{
		{
			name: "named", deploymentName: "staging",
			args: []string{"config", "set", "--deployment", "staging"},
		},
		{name: "default", deploymentName: "default", args: []string{"config", "set"}},
	} {
		// When: command and early flag resolution select a deployment.
		nameFlag := ""
		if testCase.name == "named" {
			nameFlag = testCase.deploymentName
		}
		cmd, state := commandWithDeploymentSelection(t, "", nameFlag)
		fromCommand, _, err := resolveDeploymentDir(cmd, state)
		if err != nil {
			t.Fatal(err)
		}
		fromRawArgs, err := deploymentDirFromRawArgs(testCase.args)
		if err != nil {
			t.Fatal(err)
		}

		// Then: both use the kept legacy directory.
		expected := filepath.Join(legacyRoot, testCase.deploymentName)
		if fromCommand.Root() != expected || fromRawArgs.Root() != expected {
			t.Fatalf(
				"expected %q, got command=%q raw=%q",
				expected, fromCommand.Root(), fromRawArgs.Root(),
			)
		}
	}
}
