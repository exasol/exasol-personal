// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localports"
	"github.com/exasol/exasol-personal/internal/localruntime"
	"github.com/exasol/exasol-personal/internal/resource"
)

type unavailablePortBackend struct {
	deploymentBackend

	err error
}

func (backend unavailablePortBackend) Deploy(
	context.Context,
	io.Writer,
	io.Writer,
	DeployOptions,
) DeploymentLifecycleResult {
	return DeploymentLifecycleResult{Database: backend.err}
}

func (backend unavailablePortBackend) Start(
	context.Context,
	io.Writer,
	io.Writer,
	int,
) DeploymentLifecycleResult {
	return DeploymentLifecycleResult{Database: backend.err}
}

func newUnavailablePortBackend() unavailablePortBackend {
	return unavailablePortBackend{err: &localports.UnavailableError{
		Service: "db",
		Port:    28563,
		Cause:   errors.New("runtime command failed"),
	}}
}

func TestRestoreStateAfterUnavailableLocalPortPreservesCauseAndMarksRecovery(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name string
		want any
	}{
		{name: "initialized", want: &config.WorkflowStateInitialized{}},
		{name: "stopped", want: &config.WorkflowStateStopped{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			deployment := config.NewDeploymentDir(t.TempDir())
			state := &config.ExasolPersonalState{}
			if err := state.SetWorkflowStateAndWrite(
				&config.WorkflowStateOperationInProgress{Operation: config.StartOperation},
				deployment,
			); err != nil {
				t.Fatalf("write initial state failed: %v", err)
			}
			commandErr := errors.New("runtime command failed")
			portErr := &localports.UnavailableError{
				Service: "db", Port: 28563, Cause: commandErr,
			}

			err := restoreStateAfterUnavailableLocalPort(
				state, deployment, test.want, portErr,
			)

			if !errors.Is(err, commandErr) {
				t.Fatalf("expected original command error in chain, got %v", err)
			}
			var recovery *LocalPortRecoveryError
			if !errors.As(err, &recovery) {
				t.Fatalf("expected recoverable local port error, got %v", err)
			}
			if recovery.Service != "db" || recovery.Port != 28563 {
				t.Fatalf("unexpected recovery details: %#v", recovery)
			}
			if strings.Contains(err.Error(), "exasol config set") {
				t.Fatalf("deploy error must not render CLI recovery guidance: %v", err)
			}
			persisted, readErr := config.ReadExasolPersonalState(deployment)
			if readErr != nil {
				t.Fatalf("read restored state failed: %v", readErr)
			}
			actual, readErr := persisted.GetWorkflowState()
			if readErr != nil {
				t.Fatalf("decode restored state failed: %v", readErr)
			}
			if fmt.Sprintf("%T", actual) != fmt.Sprintf("%T", test.want) {
				t.Fatalf("restored state is %T, want %T", actual, test.want)
			}
		})
	}
}

type failingWorkflowStateWriter struct {
	err error
}

func (writer failingWorkflowStateWriter) SetWorkflowStateAndWrite(
	any,
	config.DeploymentDir,
) error {
	return writer.err
}

func TestRestoreStateAfterUnavailableLocalPortReturnsPersistenceFailure(t *testing.T) {
	t.Parallel()

	commandErr := errors.New("runtime command failed")
	portErr := &localports.UnavailableError{
		Service: "db", Port: 28563, Cause: commandErr,
	}
	persistenceErr := errors.New("state persistence failed")

	err := restoreStateAfterUnavailableLocalPort(
		failingWorkflowStateWriter{err: persistenceErr},
		config.NewDeploymentDir(t.TempDir()),
		&config.WorkflowStateStopped{},
		portErr,
	)

	if !errors.Is(err, commandErr) || !errors.Is(err, persistenceErr) {
		t.Fatalf("expected runtime and persistence failures in chain, got %v", err)
	}
	if recovery, ok := errors.AsType[*LocalPortRecoveryError](err); ok {
		t.Fatalf("failed restoration must not be marked recoverable: %#v", recovery)
	}
	if strings.Contains(err.Error(), "exasol config set") {
		t.Fatalf("failed restoration must not report unusable guidance: %v", err)
	}
}

func TestRunDeployBackendRestoresInitializedAfterUnavailablePort(t *testing.T) {
	t.Parallel()

	// Given
	deployment, state := deploymentInState(
		t,
		&config.WorkflowStateOperationInProgress{Operation: config.DeployOperation},
	)
	if err := os.MkdirAll(deployment.InstallationDir(), 0o700); err != nil {
		t.Fatalf("create installation dir failed: %v", err)
	}
	writeTestFile(t, deployment.InstallManifestPath(), `
name: Test Installation
description: test installation
install: []
`)

	// When
	err := runDeployBackend(
		context.Background(),
		context.Background(),
		state,
		deployment,
		newUnavailablePortBackend(),
		io.Discard,
		DeployOptions{},
	)

	// Then
	if _, recoverable := errors.AsType[*LocalPortRecoveryError](err); !recoverable {
		t.Fatalf("expected recoverable local port error, got %v", err)
	}
	persisted, readErr := config.ReadExasolPersonalState(deployment)
	if readErr != nil {
		t.Fatalf("read restored state failed: %v", readErr)
	}
	workflowState := mustWorkflowState(t, persisted)
	if _, initialized := workflowState.(*config.WorkflowStateInitialized); !initialized {
		t.Fatalf("expected initialized state, got %T", workflowState)
	}
}

func TestRunStartBackendRestoresStoppedAfterUnavailablePort(t *testing.T) {
	t.Parallel()

	deployment, state := deploymentInState(
		t,
		&config.WorkflowStateOperationInProgress{Operation: config.StartOperation},
	)

	err := runStartBackend(
		context.Background(),
		state,
		deployment,
		newUnavailablePortBackend(),
		io.Discard,
		0,
	)

	if _, recoverable := errors.AsType[*LocalPortRecoveryError](err); !recoverable {
		t.Fatalf("expected recoverable local port error, got %v", err)
	}
	persisted, readErr := config.ReadExasolPersonalState(deployment)
	if readErr != nil {
		t.Fatalf("read restored state failed: %v", readErr)
	}
	workflowState := mustWorkflowState(t, persisted)
	if _, stopped := workflowState.(*config.WorkflowStateStopped); !stopped {
		t.Fatalf("expected stopped state, got %T", workflowState)
	}
}

func TestWorkflowStatePermitsStart_RunsRecoverableStates(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name  string
		state any
	}{
		{name: "stopped", state: &config.WorkflowStateStopped{}},
		{
			name:  "operation_in_progress_start",
			state: &config.WorkflowStateOperationInProgress{Operation: config.StartOperation},
		},
		{
			name: "interrupted_during_start",
			state: &config.WorkflowStateInterrupted{
				InterruptedDuringOperation: config.StartOperation,
			},
		},
		{
			name: "interrupted_during_stop",
			state: &config.WorkflowStateInterrupted{
				InterruptedDuringOperation: config.StopOperation,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			exasolState := &config.ExasolPersonalState{}
			if err := exasolState.SetWorkflowState(test.state); err != nil {
				t.Fatalf("set workflow state failed: %v", err)
			}

			decision, err := workflowStatePermitsStart(
				context.Background(),
				exasolState,
				config.NewDeploymentDir(t.TempDir()),
			)
			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
			if !decision.shouldRun {
				t.Fatalf("expected %s deployment to require backend start", test.name)
			}
		})
	}
}

//nolint:paralleltest // Mutates package-level getStatusForStart.
func TestWorkflowStatePermitsStart_SkipsStartForReadyDeployment(t *testing.T) {
	// Given: a running deployment whose database is already ready.
	exasolState := &config.ExasolPersonalState{}
	if err := exasolState.SetWorkflowState(&config.WorkflowStateRunning{}); err != nil {
		t.Fatalf("set workflow state failed: %v", err)
	}

	originalGetStatusForStart := getStatusForStart
	getStatusForStart = func(
		_ context.Context,
		_ config.DeploymentDir,
		checkConnection bool,
	) (*StatusOutput, error) {
		if !checkConnection {
			t.Fatal("expected start check to verify database readiness")
		}

		return &StatusOutput{Status: StatusDatabaseReady}, nil
	}
	t.Cleanup(func() {
		getStatusForStart = originalGetStatusForStart
	})

	// When: start permission is checked.
	decision, err := workflowStatePermitsStart(
		context.Background(),
		exasolState,
		config.NewDeploymentDir(t.TempDir()),
	)
	// Then: the caller can return successfully without starting the backend again.
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if decision.shouldRun {
		t.Fatal("expected ready deployment to skip backend start")
	}
	if !decision.showConnectionInstructions {
		t.Fatal("expected ready deployment to show connection instructions")
	}
	if !strings.Contains(decision.guidance, "already ready") {
		t.Fatalf("expected already-ready guidance, got %q", decision.guidance)
	}
}

//nolint:paralleltest // Mutates package-level getStatusForStart.
func TestWorkflowStatePermitsStart_GuidesForRunningDeploymentThatIsNotReady(t *testing.T) {
	// Given: a running deployment whose database is not ready.
	deployment := config.NewDeploymentDir(t.TempDir())
	exasolState := &config.ExasolPersonalState{}
	if err := exasolState.SetWorkflowStateAndWrite(
		&config.WorkflowStateRunning{},
		deployment,
	); err != nil {
		t.Fatalf("write workflow state failed: %v", err)
	}

	originalGetStatusForStart := getStatusForStart
	getStatusForStart = func(
		_ context.Context,
		_ config.DeploymentDir,
		_ bool,
	) (*StatusOutput, error) {
		return &StatusOutput{Status: StatusDatabaseConnectionFailed}, nil
	}
	t.Cleanup(func() {
		getStatusForStart = originalGetStatusForStart
	})

	// When: start permission is checked.
	decision, err := workflowStatePermitsStart(
		context.Background(),
		exasolState,
		deployment,
	)
	// Then: the command gives next-step guidance without retrying the backend.
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if decision.shouldRun {
		t.Fatal("expected non-ready running deployment to skip backend start")
	}
	for _, expected := range []string{"not ready", "exasol status", "exasol stop", "exasol start"} {
		if !strings.Contains(decision.guidance, expected) {
			t.Fatalf("expected guidance to contain %q, got %q", expected, decision.guidance)
		}
	}
}

func TestWorkflowStatePermitsStart_GuidesForInitializedDeployment(t *testing.T) {
	t.Parallel()

	// Given: a deployment that has not been deployed yet.
	exasolState := &config.ExasolPersonalState{}
	if err := exasolState.SetWorkflowState(&config.WorkflowStateInitialized{}); err != nil {
		t.Fatalf("set workflow state failed: %v", err)
	}

	// When: start permission is checked.
	decision, err := workflowStatePermitsStart(
		context.Background(),
		exasolState,
		config.NewDeploymentDir(t.TempDir()),
	)
	// Then: the caller gets guidance instead of an unexpected-status error.
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if decision.shouldRun {
		t.Fatal("expected initialized deployment to skip backend start")
	}
	for _, expected := range []string{"initialized", "exasol deploy"} {
		if !strings.Contains(decision.guidance, expected) {
			t.Fatalf("expected guidance to contain %q, got %q", expected, decision.guidance)
		}
	}
}

func TestWorkflowStatePermitsStop_RequiresStopForRunningDeployment(t *testing.T) {
	t.Parallel()

	// Given: a deployment that is running.
	exasolState := &config.ExasolPersonalState{}
	if err := exasolState.SetWorkflowState(&config.WorkflowStateRunning{}); err != nil {
		t.Fatalf("set workflow state failed: %v", err)
	}

	// When: stop permission is checked.
	decision, err := workflowStatePermitsStop(exasolState)
	// Then: the caller should stop the backend.
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if !decision.shouldRun {
		t.Fatal("expected running deployment to require backend stop")
	}
}

// The caller holds the deployment lock, so a recorded operation is a leftover of
// a launcher that was killed.
func TestWorkflowStatePermitsStop_RunsForAbandonedStart(t *testing.T) {
	t.Parallel()

	// Given
	_, state := deploymentInState(
		t, &config.WorkflowStateOperationInProgress{Operation: config.StartOperation},
	)

	// When
	decision, err := workflowStatePermitsStop(state)
	// Then
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if !decision.shouldRun {
		t.Fatalf("expected stop to run, got guidance %q", decision.guidance)
	}
}

func TestWorkflowStatePermitsStop_GuidesForAlreadyStoppedDeployment(t *testing.T) {
	t.Parallel()

	// Given: a deployment that is already stopped.
	exasolState := &config.ExasolPersonalState{}
	if err := exasolState.SetWorkflowState(&config.WorkflowStateStopped{}); err != nil {
		t.Fatalf("set workflow state failed: %v", err)
	}

	// When: stop permission is checked.
	decision, err := workflowStatePermitsStop(exasolState)
	// Then: the caller gets an idempotent no-op decision.
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if decision.shouldRun {
		t.Fatal("expected stopped deployment to skip backend stop")
	}
	if !strings.Contains(decision.guidance, "already stopped") {
		t.Fatalf("expected already-stopped guidance, got %q", decision.guidance)
	}
}

func TestWorkflowStatePermitsStop_GuidesForInitializedDeployment(t *testing.T) {
	t.Parallel()

	// Given: a deployment that has not been deployed yet.
	exasolState := &config.ExasolPersonalState{}
	if err := exasolState.SetWorkflowState(&config.WorkflowStateInitialized{}); err != nil {
		t.Fatalf("set workflow state failed: %v", err)
	}

	// When: stop permission is checked.
	decision, err := workflowStatePermitsStop(exasolState)
	// Then: the caller gets guidance instead of an unexpected-status error.
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if decision.shouldRun {
		t.Fatal("expected initialized deployment to skip backend stop")
	}
	for _, expected := range []string{"nothing to stop", "exasol deploy"} {
		if !strings.Contains(decision.guidance, expected) {
			t.Fatalf("expected guidance to contain %q, got %q", expected, decision.guidance)
		}
	}
}

// writeFakeStoppedRunner builds a Manager whose runner reports a runtime that
// is not running, both directly and through the Podman container probe the
// host runtimes use.
func writeFakeStoppedRunner(t *testing.T) *resource.Resolver {
	t.Helper()

	script := "#!/bin/sh\n" +
		"if [ \"$1\" = status ]; then echo '{\"running\":false}'; exit 0; fi\n" +
		"if [ \"$1\" = run ]; then\n" +
		"  shift; [ \"$1\" = -- ]; shift\n" +
		"  if [ \"$1 $2\" = 'podman ps' ]; then echo '[]'; exit 0; fi\n" +
		"fi\n" +
		"exit 1\n"

	return newTestResolverForRunner(t, []byte(script))
}

func TestRecordLifecycleFailureRestoresPriorStateWhenRuntimeStopped(t *testing.T) {
	t.Parallel()
	skipOnWindows(t)

	deployment := newLocalTestDeployment(t)
	ensureLocalRuntimeWorkDir(t, deployment)
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("read state failed: %v", err)
	}
	if err := state.SetWorkflowStateAndWrite(
		&config.WorkflowStateOperationInProgress{Operation: config.StartOperation},
		deployment,
	); err != nil {
		t.Fatalf("write workflow state failed: %v", err)
	}
	ctx := resource.NewContext(context.Background(), writeFakeStoppedRunner(t))
	cause := errors.New("runtime reported an unrecognized diagnostic")

	failure := recordLifecycleFailure(
		ctx,
		state,
		deployment,
		config.StartOperation,
		&config.WorkflowStateStopped{},
		cause,
	)

	if !errors.Is(failure, cause) {
		t.Fatalf("expected the original cause to be preserved, got %v", failure)
	}
	if _, retryable := errors.AsType[*LocalRetryableFailureError](failure); !retryable {
		t.Fatalf("expected a retryable local failure so the recovery guidance is offered, "+
			"got %T", failure)
	}
	persisted, readErr := config.ReadExasolPersonalState(deployment)
	if readErr != nil {
		t.Fatalf("read restored state failed: %v", readErr)
	}
	workflowState := mustWorkflowState(t, persisted)
	if _, stopped := workflowState.(*config.WorkflowStateStopped); !stopped {
		t.Fatalf("expected stopped state, got %T", workflowState)
	}
}

// newStrandedVMDeployment returns a deployment in the given state whose VM runs
// while its database container is between two restarts.
func newStrandedVMDeployment(
	t *testing.T, workflowState any,
) (context.Context, config.DeploymentDir, *config.ExasolPersonalState) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("only the macOS runtime has a virtual machine")
	}

	script := `#!/bin/sh
case "$1" in
  status) if [ -f vm-down ]; then echo '{"running":false}'; else echo '{"running":true}'; fi ;;
  stop) touch vm-down ;;
  run)
    case "$*" in
      *"podman ps"*) echo '[{"Names":["exasol-db-local-test"],"State":"exited"}]' ;;
    esac ;;
  *) exit 1 ;;
esac
`
	deployment := newLocalTestDeployment(t)
	ensureLocalRuntimeWorkDir(t, deployment)
	if err := os.MkdirAll(
		filepath.Join(newLocalRuntimeTestPaths(deployment).WorkDir, "vm"), 0o700,
	); err != nil {
		t.Fatalf("create VM dir failed: %v", err)
	}
	if err := os.MkdirAll(deployment.InstallationDir(), 0o700); err != nil {
		t.Fatalf("create installation dir failed: %v", err)
	}
	if err := writeLocalDeploymentArtifacts(deployment, &localruntime.VMRuntimeEndpoint{
		DBPort: 28563,
	}); err != nil {
		t.Fatalf("write deployment artifacts failed: %v", err)
	}
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("read state failed: %v", err)
	}
	if err := state.SetWorkflowStateAndWrite(workflowState, deployment); err != nil {
		t.Fatalf("write workflow state failed: %v", err)
	}
	ctx := resource.NewContext(
		context.Background(), newTestResolverForRunner(t, []byte(script)),
	)

	return ctx, deployment, state
}

func assertVMAndState(
	t *testing.T, deployment config.DeploymentDir, wantRunning bool, wantState any,
) {
	t.Helper()

	marker := filepath.Join(newLocalRuntimeTestPaths(deployment).WorkDir, "vm-down")
	if _, err := os.Stat(marker); os.IsNotExist(err) != wantRunning {
		t.Fatalf("expected VM running = %t, got marker error %v", wantRunning, err)
	}
	persisted, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		t.Fatalf("read state failed: %v", err)
	}
	if workflowState := mustWorkflowState(t, persisted); !reflect.DeepEqual(
		workflowState, wantState,
	) {
		t.Fatalf("expected state %#v, got %#v", wantState, workflowState)
	}
}

func TestStopShutsDownVMWithoutDatabase(t *testing.T) {
	t.Parallel()

	failed := &config.WorkflowStateDeploymentFailed{Error: "boom"}
	interrupted := &config.WorkflowStateInterrupted{
		InterruptedDuringOperation: config.DeployOperation,
	}
	abandoned := &config.WorkflowStateOperationInProgress{Operation: config.DeployOperation}
	for name, test := range map[string]struct{ recorded, want any }{
		"recorded as stopped": {&config.WorkflowStateStopped{}, &config.WorkflowStateStopped{}},
		"recorded as running": {&config.WorkflowStateRunning{}, &config.WorkflowStateStopped{}},
		// These states keep `exasol deploy` available.
		"failed deployment":           {failed, failed},
		"interrupted deploy":          {interrupted, interrupted},
		"deploy of a killed launcher": {abandoned, abandoned},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			ctx, deployment, _ := newStrandedVMDeployment(t, test.recorded)

			// When
			err := Stop(ctx, deployment, false)
			// Then
			if err != nil {
				t.Fatalf("expected stop to succeed, got %v", err)
			}
			assertVMAndState(t, deployment, false, test.want)
		})
	}
}

func TestStartAndDeployRefuseLeftoverVM(t *testing.T) {
	t.Parallel()

	start := func(ctx context.Context, deployment config.DeploymentDir) error {
		return Start(ctx, deployment, false, StartOptions{})
	}
	deploy := func(ctx context.Context, deployment config.DeploymentDir) error {
		return Deploy(ctx, deployment, false, DeployOptions{})
	}
	for name, test := range map[string]struct {
		run      func(context.Context, config.DeploymentDir) error
		recorded any
		retry    string
	}{
		"start": {start, &config.WorkflowStateStopped{}, config.StartOperation},
		"deploy of a running deployment": {
			deploy, &config.WorkflowStateRunning{}, config.StartOperation,
		},
		"deploy of a failed deployment": {
			deploy, &config.WorkflowStateDeploymentFailed{Error: "boom"}, config.DeployOperation,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			ctx, deployment, _ := newStrandedVMDeployment(t, test.recorded)

			// When
			err := test.run(ctx, deployment)

			// Then it names the retry and changes nothing
			left, ok := errors.AsType[*LocalRuntimeLeftRunningError](err)
			if !ok || left.RetryCommand != test.retry {
				t.Fatalf("expected a refusal with retry %q, got %v", test.retry, err)
			}
			assertVMAndState(t, deployment, true, test.recorded)
		})
	}
}

func TestRecordLifecycleFailureKeepsRuntimeItDidNotStart(t *testing.T) {
	t.Parallel()

	// Given
	ctx, deployment, state := newStrandedVMDeployment(
		t, &config.WorkflowStateOperationInProgress{Operation: config.StartOperation},
	)

	// When
	_ = recordLifecycleFailure(
		ctx, state, deployment, config.StartOperation, &config.WorkflowStateStopped{},
		&LocalRuntimeLeftRunningError{Cause: errors.New("not ready")},
	)

	// Then
	assertVMAndState(t, deployment, true, &config.WorkflowStateRunning{})
}

func TestRecordLifecycleFailureStopsVMWithoutDatabase(t *testing.T) {
	t.Parallel()

	// Given
	ctx, deployment, state := newStrandedVMDeployment(
		t, &config.WorkflowStateOperationInProgress{Operation: config.StartOperation},
	)
	cause := errors.New("start failed")

	// When
	failure := recordLifecycleFailure(
		ctx, state, deployment, config.StartOperation, &config.WorkflowStateStopped{}, cause,
	)

	// Then
	if !errors.Is(failure, cause) {
		t.Fatalf("expected the original cause to be preserved, got %v", failure)
	}
	assertVMAndState(t, deployment, false, &config.WorkflowStateStopped{})
}

// A cloud deployment keeps the interrupted state: only local deployments have a
// runtime the launcher can bring to a known state and retry against.
func TestRecordLifecycleFailureMarksCloudDeploymentInterrupted(t *testing.T) {
	t.Parallel()

	deployment, state := deploymentInState(
		t,
		&config.WorkflowStateOperationInProgress{Operation: config.StartOperation},
	)
	cause := errors.New("backend failed for an unrelated reason")

	failure := recordLifecycleFailure(
		context.Background(),
		state,
		deployment,
		config.StartOperation,
		&config.WorkflowStateStopped{},
		cause,
	)

	if !errors.Is(failure, cause) {
		t.Fatalf("expected the original cause to be preserved, got %v", failure)
	}
	persisted, readErr := config.ReadExasolPersonalState(deployment)
	if readErr != nil {
		t.Fatalf("read persisted state failed: %v", readErr)
	}
	workflowState := mustWorkflowState(t, persisted)
	interrupted, isInterrupted := workflowState.(*config.WorkflowStateInterrupted)
	if !isInterrupted {
		t.Fatalf("expected interrupted state, got %T", workflowState)
	}
	if interrupted.InterruptedDuringOperation != config.StartOperation {
		t.Fatalf("expected the start operation to be recorded, got %q",
			interrupted.InterruptedDuringOperation)
	}
}
