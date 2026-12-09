// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/presets"
)

func TestInitDeployment_CopiesSelectedPresetsAndPersistsVariables(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())

	// When
	err := InitDeployment(
		testResolverContext(t),
		deployment,
		InitOptions{
			Presets:        []PresetRef{{Name: "aws"}},
			Variables:      map[string]string{"cluster-size": "2"},
			CurrentVersion: "0.0.0",
		},
	)
	// Then
	if err != nil {
		t.Fatalf("InitDeployment failed: %v", err)
	}
	state := assertInitializedDeploymentState(t, deployment, "0.0.0")
	if want := []config.DeploymentPreset{
		{Name: "aws", Identity: "name:aws"},
		{Name: "ubuntu", Identity: "name:ubuntu"},
	}; !reflect.DeepEqual(state.Presets, want) {
		t.Fatalf("expected presets %#v, got %#v", want, state.Presets)
	}
	if got := state.Variables["aws"]["cluster_size"]; got != "2" {
		t.Fatalf("expected cluster_size to be persisted as 2, got %q", got)
	}
	for _, preset := range state.Presets {
		manifestPath := filepath.Join(deployment.PresetDir(preset.Name), presets.ManifestFilename)
		if _, err := os.Stat(manifestPath); err != nil {
			t.Fatalf("expected a copy of preset %q, got %v", preset.Name, err)
		}
	}
	assertInstallationVariablesFile(t, deployment)
}

// assertInitializedDeploymentState asserts that the persisted workflow state,
// identities, and version marker reflect a freshly initialized deployment.
func assertInitializedDeploymentState(
	t *testing.T,
	deployment config.DeploymentDir,
	wantVersion string,
) *config.ExasolPersonalState {
	t.Helper()

	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("expected workflow state to be readable, got error: %v", err)
	}
	if state.DeploymentVersion != wantVersion {
		t.Fatalf(
			"expected deployment version to be persisted as %q, got %q",
			wantVersion,
			state.DeploymentVersion,
		)
	}
	if strings.TrimSpace(state.DeploymentId) == "" {
		t.Fatal("expected deploymentId to be persisted, got empty")
	}
	if strings.TrimSpace(state.ClusterIdentity) == "" {
		t.Fatal("expected clusterIdentity to be persisted, got empty")
	}
	if ver, ok, err := config.ReadDeploymentVersionMarker(deployment); err != nil {
		t.Fatalf("expected deployment version marker to be readable, got error: %v", err)
	} else if !ok {
		t.Fatalf("expected deployment version marker %q to exist",
			config.DeploymentVersionMarkerFileName)
	} else if ver != wantVersion {
		t.Fatalf("expected deployment version marker to be %q, got %q", wantVersion, ver)
	}
	workflowState, err := state.GetWorkflowState()
	if err != nil {
		t.Fatalf("expected workflow state to be set, got error: %v", err)
	}
	if _, ok := workflowState.(*config.WorkflowStateInitialized); !ok {
		t.Fatalf("expected Initialized workflow state, got %T", workflowState)
	}

	return state
}

// assertInstallationVariablesFile asserts that the init function of the
// installation preset wrote the values the nodes read.
func assertInstallationVariablesFile(t *testing.T, deployment config.DeploymentDir) {
	t.Helper()

	installVarsPath := filepath.Join(
		deployment.PresetDir("ubuntu"),
		"files", "root", "etc", "exasol_launcher", "installation.json",
	)
	installData, err := os.ReadFile(installVarsPath)
	if err != nil {
		t.Fatalf("expected %s to exist, got read error: %v", installVarsPath, err)
	}
	installContent := string(installData)
	for _, key := range []string{"deployment_id", "cluster_identity", "version_check_url"} {
		if !strings.Contains(installContent, `"`+key+`"`) {
			t.Fatalf("expected installation vars to contain %s, got: %s", key, installContent)
		}
	}
}

func TestInitDeployment_CreatesDeploymentDir(t *testing.T) {
	t.Parallel()

	// Given
	root := t.TempDir()
	deploymentDir := filepath.Join(root, "deployment")
	deployment := config.NewDeploymentDir(deploymentDir)

	// When
	err := InitDeployment(
		testResolverContext(t),
		deployment,
		InitOptions{Presets: []PresetRef{{Name: "aws"}}},
	)
	// Then
	if err != nil {
		t.Fatalf("InitDeployment failed: %v", err)
	}

	info, _ := os.Stat(deploymentDir)
	if !info.IsDir() {
		t.Fatal("Deployment directory does not exist")
	}
}

func TestInitDeployment_ErrWhenDirNotEmpty(t *testing.T) {
	t.Parallel()

	// Given
	deploymentDir := t.TempDir()
	deployment := config.NewDeploymentDir(deploymentDir)
	nonEmptyPath := filepath.Join(deploymentDir, "not-empty")
	if err := os.WriteFile(nonEmptyPath, []byte("x"), 0o600); err != nil {
		t.Fatalf("write preexisting file failed: %v", err)
	}

	// When
	err := InitDeployment(
		testResolverContext(t),
		deployment,
		InitOptions{Presets: []PresetRef{{Name: "aws"}}},
	)

	// Then
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), ErrDeploymentDirectoryNotEmpty.Error()) {
		t.Fatalf("expected ErrDeploymentDirectoryNotEmpty, got: %v", err)
	}
}
