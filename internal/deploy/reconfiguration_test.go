// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/resource"
)

func TestEnsureDeploymentPresetIdentityMatches_RejectsDifferentPreset(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	if err := InitDeployment(
		testResolverContext(t),
		deployment,
		InitOptions{Presets: []PresetRef{{Name: "aws"}}, CurrentVersion: "0.0.0"},
	); err != nil {
		t.Fatalf("initial init failed: %v", err)
	}

	// When
	err := EnsureDeploymentPresetIdentityMatches(
		testResolverContext(t),
		deployment,
		[]PresetRef{{Name: "stackit"}},
	)

	// Then
	if !errors.Is(err, ErrDeploymentPresetMismatch) {
		t.Fatalf("expected preset mismatch, got %v", err)
	}
}

func TestSetDeploymentConfiguration_UpdatesVariablesAndPreservesStateFiles(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t)
	mgr := resource.FromContext(ctx)

	deployment := config.NewDeploymentDir(t.TempDir())
	if err := InitDeployment(
		ctx,
		deployment,
		InitOptions{
			Presets:        []PresetRef{{Name: "aws"}},
			Variables:      map[string]string{"cluster-size": "2"},
			CurrentVersion: "0.0.0",
		},
	); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	statePath := filepath.Join(deployment.PresetDir("aws"), "terraform.tfstate")
	if err := os.WriteFile(statePath, []byte("state"), 0o600); err != nil {
		t.Fatalf("write state file failed: %v", err)
	}
	tofuBinaryPath, err := mgr.Resolve(ctx, "tofu")
	if err != nil {
		t.Fatalf("resolve tofu binary path failed: %v", err)
	}
	if err := os.Remove(tofuBinaryPath); err != nil {
		t.Fatalf("remove tofu binary before config set failed: %v", err)
	}

	// When
	if _, err := SetDeploymentConfiguration(
		ctx, map[string]string{"cluster-size": "3"}, deployment,
	); err != nil {
		t.Fatalf("config set failed: %v", err)
	}

	// Then
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("expected state file to be preserved, got %v", err)
	}
	if _, err := os.Stat(tofuBinaryPath); !os.IsNotExist(err) {
		t.Fatalf("expected config set not to recreate tofu binary, got %v", err)
	}
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("read state failed: %v", err)
	}
	if got := state.Variables["aws"]["cluster_size"]; got != "3" {
		t.Fatalf("expected updated cluster size 3, got %q", got)
	}
}

func TestSetDeploymentConfiguration_PreservesDeploymentCreatedAt(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	if err := InitDeployment(
		testResolverContext(t),
		deployment,
		InitOptions{Presets: []PresetRef{{Name: "aws"}}, CurrentVersion: "0.0.0"},
	); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	createdAt, err := time.Parse(time.RFC3339, "2001-02-03T04:05:06Z")
	if err != nil {
		t.Fatalf("parse createdAt failed: %v", err)
	}
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("read state failed: %v", err)
	}
	state.CreatedAt = createdAt
	if err := config.WriteExasolPersonalState(state, deployment); err != nil {
		t.Fatalf("write state failed: %v", err)
	}

	// When
	if _, err := SetDeploymentConfiguration(
		testResolverContext(t), map[string]string{"cluster-size": "3"}, deployment,
	); err != nil {
		t.Fatalf("config set failed: %v", err)
	}

	// Then
	state, err = config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("read state failed: %v", err)
	}
	if !state.CreatedAt.Equal(createdAt) {
		t.Fatalf("expected createdAt %s to be preserved, got %s", createdAt, state.CreatedAt)
	}
}

func TestWorkflowStatePermitsConfigure_RejectsCloudNonInitializedStates(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name  string
		state any
	}{
		{name: "running", state: &config.WorkflowStateRunning{}},
		{name: "stopped", state: &config.WorkflowStateStopped{}},
		{name: "deployment_failed", state: &config.WorkflowStateDeploymentFailed{Error: "boom"}},
		{
			name: "interrupted_during_deploy",
			state: &config.WorkflowStateInterrupted{
				InterruptedDuringOperation: config.DeployOperation,
			},
		},
		{
			name: "interrupted_during_destroy",
			state: &config.WorkflowStateInterrupted{
				InterruptedDuringOperation: config.DestroyOperation,
			},
		},
		{
			name: "operation_in_progress",
			state: &config.WorkflowStateOperationInProgress{
				Operation: config.DeployOperation,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			exasolState := &config.ExasolPersonalState{}
			if err := exasolState.SetWorkflowState(test.state); err != nil {
				t.Fatalf("set workflow state failed: %v", err)
			}

			err := WorkflowStatePermitsConfigure(exasolState, false)

			if !errors.Is(err, ErrConfigureNotAllowed) {
				t.Fatalf("expected ErrConfigureNotAllowed, got %v", err)
			}
			if !strings.Contains(err.Error(), "run `exasol destroy`") {
				t.Fatalf("expected destroy guidance, got %v", err)
			}
			if !strings.Contains(err.Error(), "exasol remove") {
				t.Fatalf("expected remove guidance, got %v", err)
			}
		})
	}
}

func TestWorkflowStatePermitsConfigure_AllowsStoppedLocalDeployment(t *testing.T) {
	t.Parallel()

	exasolState := &config.ExasolPersonalState{}
	if err := exasolState.SetWorkflowState(&config.WorkflowStateStopped{}); err != nil {
		t.Fatalf("set workflow state failed: %v", err)
	}

	if err := WorkflowStatePermitsConfigure(exasolState, true); err != nil {
		t.Fatalf("expected stopped local configuration to be allowed, got %v", err)
	}
}

func TestWorkflowStatePermitsConfigure_GuidesActiveLocalDeploymentToStop(t *testing.T) {
	t.Parallel()

	for _, workflowState := range []any{
		&config.WorkflowStateRunning{},
		&config.WorkflowStateOperationInProgress{Operation: config.DeployOperation},
	} {
		exasolState := &config.ExasolPersonalState{}
		if err := exasolState.SetWorkflowState(workflowState); err != nil {
			t.Fatalf("set workflow state failed: %v", err)
		}

		err := WorkflowStatePermitsConfigure(exasolState, true)
		if !errors.Is(err, ErrConfigureNotAllowed) ||
			!strings.Contains(err.Error(), "exasol stop") {
			t.Fatalf("expected local stop guidance, got %v", err)
		}
	}
}

func TestStoppedLocalDeploymentCanBeSetAndResetAll(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t)
	deployment := config.NewDeploymentDir(t.TempDir())
	if err := InitDeployment(
		ctx,
		deployment,
		InitOptions{
			Presets:        []PresetRef{{Name: "local"}},
			Variables:      map[string]string{localPortsConfigName: "db:18563"},
			CurrentVersion: "0.0.0",
		},
	); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("read state failed: %v", err)
	}
	if err := state.SetWorkflowStateAndWrite(
		&config.WorkflowStateStopped{}, deployment,
	); err != nil {
		t.Fatalf("set stopped state failed: %v", err)
	}

	// When
	updated, err := SetDeploymentConfiguration(
		ctx, map[string]string{localPortsConfigName: "db:28563"}, deployment,
	)
	// Then
	if err != nil {
		t.Fatalf("config set failed: %v", err)
	}
	updatedPorts := deploymentConfigValueByName(
		t, updated.Presets[0].Options, localPortsConfigName,
	)
	if updated.ApplyCommand != "start" || updatedPorts.RawValue != "db:28563" {
		t.Fatalf("unexpected stopped-local update: %#v", updated)
	}

	// When
	reset, err := ResetDeploymentConfiguration(ctx, deployment, nil, true)
	// Then
	if err != nil {
		t.Fatalf("config reset failed: %v", err)
	}
	if reset.ApplyCommand != "start" {
		t.Fatalf("expected start guidance, got %#v", reset)
	}
	for _, value := range reset.Presets[0].Options {
		// The automatic port default is saved as the port it resolves to.
		if value.Name == localPortsConfigName {
			if !strings.HasPrefix(value.RawValue, "db:") || value.RawValue == "db:28563" {
				t.Fatalf("expected an automatic port after reset, got %#v", value)
			}

			continue
		}
		if value.RawValue != value.RawDefault {
			t.Fatalf("expected %s to be reset to its default, got %#v", value.Name, value)
		}
	}
	state, err = config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("read state after reset failed: %v", err)
	}
	if _, ok := mustWorkflowState(t, state).(*config.WorkflowStateStopped); !ok {
		t.Fatalf("expected stopped state to be preserved, got %T", mustWorkflowState(t, state))
	}
}

func deploymentConfigValueByName(
	t *testing.T,
	values []DeploymentConfigValue,
	name string,
) DeploymentConfigValue {
	t.Helper()
	for _, value := range values {
		if value.Name == name {
			return value
		}
	}
	t.Fatalf("configuration option %q not found in %#v", name, values)

	return DeploymentConfigValue{}
}

func mustWorkflowState(t *testing.T, state *config.ExasolPersonalState) any {
	t.Helper()
	workflowState, err := state.GetWorkflowState()
	if err != nil {
		t.Fatalf("read workflow state failed: %v", err)
	}

	return workflowState
}

// deploymentInState returns an initialized deployment whose persisted workflow state has
// been set to workflowState, plus the state handle for guards that take one.
func deploymentInState(
	t *testing.T,
	workflowState any,
) (config.DeploymentDir, *config.ExasolPersonalState) {
	t.Helper()

	deployment := config.NewDeploymentDir(t.TempDir())
	writeMinimalInitializedDeployment(t, deployment)
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("read state failed: %v", err)
	}
	if err := state.SetWorkflowStateAndWrite(workflowState, deployment); err != nil {
		t.Fatalf("write workflow state failed: %v", err)
	}

	return deployment, state
}

// assertBlockedStateError asserts that a blocked lifecycle guard returned an actionable
// error: it unwraps to the sentinel, names the current state and deployment directory,
// includes the expected recovery guidance, and never labels the state "unexpected".
func assertBlockedStateError(
	t *testing.T,
	deployment config.DeploymentDir,
	err error,
	sentinel error,
	wantStatus string,
	wantGuidance ...string,
) {
	t.Helper()

	if err == nil {
		t.Fatal("expected command to be blocked, got nil")
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel %v, got %v", sentinel, err)
	}
	msg := err.Error()
	if !strings.Contains(msg, wantStatus) {
		t.Fatalf("expected message to name state %q, got %q", wantStatus, msg)
	}
	if !strings.Contains(msg, deployment.Root()) {
		t.Fatalf("expected message to name dir %q, got %q", deployment.Root(), msg)
	}
	if strings.Contains(msg, "unexpected") {
		t.Fatalf("recoverable state must not be labelled \"unexpected\", got %q", msg)
	}
	for _, guidance := range wantGuidance {
		if !strings.Contains(msg, guidance) {
			t.Fatalf("expected recovery guidance %q, got %q", guidance, msg)
		}
	}
}

func assertContainsAll(t *testing.T, message string, wantSubstrings ...string) {
	t.Helper()

	for _, substring := range wantSubstrings {
		if !strings.Contains(message, substring) {
			t.Fatalf("expected message to contain %q, got %q", substring, message)
		}
	}
}

func TestWorkflowStatePermitsDeploy_BlockedStatesSurfaceRecoveryGuidance(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name         string
		state        any
		sentinel     error
		wantStatus   string
		wantGuidance []string
	}{
		{
			name: "interrupted_during_destroy",
			state: &config.WorkflowStateInterrupted{
				InterruptedDuringOperation: config.DestroyOperation,
			},
			sentinel:     ErrUnexpectedDeploymentStatus,
			wantStatus:   StatusInterrupted,
			wantGuidance: []string{"Interrupted during", "destroy"},
		},
		{
			name:         "stopped",
			state:        &config.WorkflowStateStopped{},
			sentinel:     ErrUnexpectedDeploymentStatus,
			wantStatus:   StatusStopped,
			wantGuidance: []string{"start", "destroy"},
		},
		{
			name: "operation_in_progress_non_deploy",
			state: &config.WorkflowStateOperationInProgress{
				Operation: config.DestroyOperation,
			},
			sentinel:     ErrUnspportedOperation,
			wantStatus:   StatusOperationInProgress,
			wantGuidance: []string{"destroy"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			deployment, state := deploymentInState(t, test.state)
			err := WorkflowStatePermitsDeploy(state, deployment)
			assertBlockedStateError(
				t, deployment, err, test.sentinel, test.wantStatus, test.wantGuidance...,
			)
		})
	}
}

func TestWorkflowStatePermitsDeploy_PermittedStates(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name  string
		state any
	}{
		{name: "initialized", state: &config.WorkflowStateInitialized{}},
		{name: "deployment_failed", state: &config.WorkflowStateDeploymentFailed{Error: "boom"}},
		{name: "running", state: &config.WorkflowStateRunning{}},
		{
			name:  "operation_in_progress_deploy",
			state: &config.WorkflowStateOperationInProgress{Operation: config.DeployOperation},
		},
		{
			name: "interrupted_during_deploy",
			state: &config.WorkflowStateInterrupted{
				InterruptedDuringOperation: config.DeployOperation,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			deployment, state := deploymentInState(t, test.state)
			if err := WorkflowStatePermitsDeploy(state, deployment); err != nil {
				t.Fatalf("expected deploy to be permitted, got %v", err)
			}
		})
	}
}

func TestWorkflowStatePermitsConnect_BlockedStatesSurfaceRecoveryGuidance(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name         string
		state        any
		wantStatus   string
		wantGuidance []string
	}{
		{
			name:         "initialized",
			state:        &config.WorkflowStateInitialized{},
			wantStatus:   StatusInitialized,
			wantGuidance: []string{"deploy"},
		},
		{
			name:         "stopped",
			state:        &config.WorkflowStateStopped{},
			wantStatus:   StatusStopped,
			wantGuidance: []string{"start"},
		},
		{
			name: "interrupted_during_destroy",
			state: &config.WorkflowStateInterrupted{
				InterruptedDuringOperation: config.DestroyOperation,
			},
			wantStatus:   StatusInterrupted,
			wantGuidance: []string{"destroy"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			deployment, _ := deploymentInState(t, test.state)
			err := WorkflowStatePermitsConnect(deployment)
			assertBlockedStateError(
				t, deployment, err, ErrUnexpectedDeploymentStatus, test.wantStatus,
				test.wantGuidance...,
			)
		})
	}
}

func TestWorkflowStatePermitsConnect_PermitsRunning(t *testing.T) {
	t.Parallel()

	deployment, _ := deploymentInState(t, &config.WorkflowStateRunning{})
	if err := WorkflowStatePermitsConnect(deployment); err != nil {
		t.Fatalf("expected connect to be permitted while running, got %v", err)
	}
}

func TestWorkflowStatePermitsStart_SkippedStatesSurfaceRecoveryGuidance(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name         string
		state        any
		wantGuidance []string
	}{
		{
			name:         "initialized",
			state:        &config.WorkflowStateInitialized{},
			wantGuidance: []string{"deploy"},
		},
		{
			name:         "deployment_failed",
			state:        &config.WorkflowStateDeploymentFailed{Error: "boom"},
			wantGuidance: []string{"deploy"},
		},
		{
			name: "interrupted_during_deploy",
			state: &config.WorkflowStateInterrupted{
				InterruptedDuringOperation: config.DeployOperation,
			},
			wantGuidance: []string{"deploy"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			deployment, state := deploymentInState(t, test.state)
			decision, err := workflowStatePermitsStart(testResolverContext(t), state, deployment)
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if decision.shouldRun {
				t.Fatal("expected start to be skipped")
			}
			assertContainsAll(
				t, decision.guidance, test.wantGuidance...,
			)
		})
	}
}

func TestWorkflowStatePermitsStop_SkippedStatesSurfaceRecoveryGuidance(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name         string
		state        any
		wantGuidance []string
	}{
		{
			name:         "initialized",
			state:        &config.WorkflowStateInitialized{},
			wantGuidance: []string{"deploy"},
		},
		{
			name:         "stopped",
			state:        &config.WorkflowStateStopped{},
			wantGuidance: []string{"already stopped"},
		},
		{
			name: "interrupted_during_deploy",
			state: &config.WorkflowStateInterrupted{
				InterruptedDuringOperation: config.DeployOperation,
			},
			wantGuidance: []string{"deploy"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			_, state := deploymentInState(t, test.state)
			decision, err := workflowStatePermitsStop(state)
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if decision.shouldRun {
				t.Fatal("expected stop to be skipped")
			}
			assertContainsAll(
				t, decision.guidance, test.wantGuidance...,
			)
		})
	}
}

func TestDestroyThenRemoveLocalDeploymentDirectoryRemovesLocalFiles(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeMinimalInitializedDeployment(t, deployment)

	// When
	if err := Destroy(testResolverContext(t), deployment, false, DestroyOptions{}); err != nil {
		t.Fatalf("destroy failed: %v", err)
	}
	if err := RemoveLocalDeploymentDirectory(testResolverContext(t), deployment); err != nil {
		t.Fatalf("remove local deployment directory failed: %v", err)
	}

	// Then
	if _, err := os.Stat(deployment.Root()); !os.IsNotExist(err) {
		t.Fatalf("expected deployment directory to be removed, got %v", err)
	}
}

func TestDestroyPreservesLocalFilesWhenDestroyFails(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeTestPreset(t, deployment, "test", `
def destroy(ctx):
    fail("destroy failed")
`)
	state := newTestInitializedState("test")
	if err := state.SetWorkflowStateAndWrite(
		&config.WorkflowStateInitialized{},
		deployment,
	); err != nil {
		t.Fatalf("write state failed: %v", err)
	}
	localPath := deployment.Resolve("local.txt")
	if err := os.WriteFile(localPath, []byte("local"), 0o600); err != nil {
		t.Fatalf("write local file failed: %v", err)
	}

	// When
	destroyErr := Destroy(testResolverContext(t), deployment, false, DestroyOptions{})

	// Then
	if destroyErr == nil {
		t.Fatal("expected destroy to fail, got nil")
	}
	if _, statErr := os.Stat(localPath); statErr != nil {
		t.Fatalf("expected local file to be preserved, got %v", statErr)
	}
	updatedState, readErr := config.ReadExasolPersonalState(deployment)
	if readErr != nil {
		t.Fatalf("read state failed: %v", readErr)
	}
	workflowState, stateErr := updatedState.GetWorkflowState()
	if stateErr != nil {
		t.Fatalf("read workflow state failed: %v", stateErr)
	}
	interrupted, ok := workflowState.(*config.WorkflowStateInterrupted)
	if !ok {
		t.Fatalf("expected interrupted workflow state, got %T", workflowState)
	}
	if interrupted.InterruptedDuringOperation != config.DestroyOperation {
		t.Fatalf("expected destroy interruption, got %q", interrupted.InterruptedDuringOperation)
	}
}

func TestRemoveLocalDeploymentDirectory_RemovesDeploymentDirectory(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeMinimalInitializedDeployment(t, deployment)
	localPath := deployment.Resolve("local.txt")
	if err := os.WriteFile(localPath, []byte("local"), 0o600); err != nil {
		t.Fatalf("write local file failed: %v", err)
	}

	// When
	if err := RemoveLocalDeploymentDirectory(testResolverContext(t), deployment); err != nil {
		t.Fatalf("remove local deployment directory failed: %v", err)
	}

	// Then
	if _, err := os.Stat(deployment.Root()); !os.IsNotExist(err) {
		t.Fatalf("expected deployment directory to be removed, got %v", err)
	}
}

func TestRemoveLocalDeploymentDirectory_RejectsNonDeploymentDirectory(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	localPath := deployment.Resolve("local.txt")
	if err := os.WriteFile(localPath, []byte("local"), 0o600); err != nil {
		t.Fatalf("write local file failed: %v", err)
	}

	// When
	err := RemoveLocalDeploymentDirectory(testResolverContext(t), deployment)

	// Then
	if !errors.Is(err, ErrNotExasolPersonalDeploymentDirectory) {
		t.Fatalf("expected ErrNotExasolPersonalDeploymentDirectory, got %v", err)
	}
	if _, statErr := os.Stat(localPath); statErr != nil {
		t.Fatalf("expected local file to be preserved, got %v", statErr)
	}
}

//nolint:paralleltest // This test intentionally changes process cwd.
func TestRemoveLocalDeploymentDirectory_RejectsCurrentDirectoryInsideDeployment(
	t *testing.T,
) {
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeMinimalInitializedDeployment(t, deployment)
	cwd := deployment.Resolve("subdir")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatalf("create cwd failed: %v", err)
	}
	t.Chdir(cwd)

	// When
	err := RemoveLocalDeploymentDirectory(testResolverContext(t), deployment)

	// Then
	if !errors.Is(err, ErrDeploymentDirectoryRemovalUnsafe) {
		t.Fatalf("expected ErrDeploymentDirectoryRemovalUnsafe, got %v", err)
	}
	if !strings.Contains(err.Error(), "change to another directory") {
		t.Fatalf("expected cwd guidance, got %v", err)
	}
	if _, statErr := os.Stat(deployment.Root()); statErr != nil {
		t.Fatalf("expected deployment directory to be preserved, got %v", statErr)
	}
}

func TestValidateDeploymentDirectoryRemovalContext_RejectsLauncherBinaryInsideDeployment(
	t *testing.T,
) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	cwd := t.TempDir()
	executable := deployment.Resolve("bin/exasol")

	// When
	err := validateDeploymentDirectoryRemovalContext(deployment, cwd, executable)

	// Then
	if !errors.Is(err, ErrDeploymentDirectoryRemovalUnsafe) {
		t.Fatalf("expected ErrDeploymentDirectoryRemovalUnsafe, got %v", err)
	}
	if !strings.Contains(err.Error(), "move the launcher binary") {
		t.Fatalf("expected launcher binary guidance, got %v", err)
	}
}

func TestValidateDeploymentDirectoryRemovalContext_AllowsOutsidePaths(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	cwd := t.TempDir()
	executable := filepath.Join(t.TempDir(), "exasol")

	// When
	err := validateDeploymentDirectoryRemovalContext(deployment, cwd, executable)
	// Then
	if err != nil {
		t.Fatalf("expected outside paths to be allowed, got %v", err)
	}
}

func writeMinimalInitializedDeployment(t *testing.T, deployment config.DeploymentDir) {
	t.Helper()

	writeTestPreset(t, deployment, "test", "")
	state := newTestInitializedState("test")
	if err := state.SetWorkflowStateAndWrite(
		&config.WorkflowStateInitialized{},
		deployment,
	); err != nil {
		t.Fatalf("write state failed: %v", err)
	}
}
