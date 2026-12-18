// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localinstall"
	"github.com/exasol/exasol-personal/internal/localruntime"
	"github.com/exasol/exasol-personal/internal/slc"
	"github.com/exasol/exasol-personal/internal/util"
)

// Internal escape hatch for fake local-runner integration tests.
const localSkipDatabaseWaitEnv = "EXASOL_LOCAL_SKIP_DB_WAIT"

// JDBC IMPORT/EXPORT expects the Java runtime at this stable path. The flavor-specific
// mount remains available for Java UDF aliases.
const currentJavaMountTarget = slc.SLCMountRoot + "/current-java"

func startPreparedLocalRuntime(
	ctx context.Context,
	runtime localruntime.Runtime,
	runtimeConfig localRuntimeConfig,
	waitTimeoutSeconds int,
	out, outErr io.Writer,
) DeploymentLifecycleResult {
	localConfig, err := toLocalRuntimeConfig(runtime.Deployment(), runtimeConfig)
	if err != nil {
		return DeploymentLifecycleResult{Database: err}
	}
	deployment := runtime.Deployment()
	localConfig.InitialPassword = func(context.Context) (string, error) {
		return resolveLocalInitialPassword(deployment)
	}
	alreadyRunning := false
	localConfig.AlreadyRunning = func() { alreadyRunning = true }
	if err := runtime.RemoveBootstrapPassword(); err != nil {
		return DeploymentLifecycleResult{Database: err}
	}
	// The process exits right after signal handlers run, so cleanup on an
	// interrupt cannot wait for this function to return.
	unregister, _ := util.RegisterOnceSignalHandler(func() {
		if err := runtime.RemoveBootstrapPassword(); err != nil {
			slog.Warn("failed to remove the initial database password after an interrupt",
				"error", err)
		}
	})
	defer unregister()

	result, started := startLocalRuntimeAndWait(
		ctx, runtime, localConfig, waitTimeoutSeconds, out, outErr,
	)
	// Read after the start: a fresh initialization records the pending check.
	verificationPending, markerErr := localCredentialVerificationPending(deployment)
	if markerErr != nil {
		result.Database = errors.Join(result.Database, markerErr)
	}
	if result.Database == nil && verificationPending &&
		os.Getenv(localSkipDatabaseWaitEnv) == "" {
		result.Database = verifyLocalStoredCredentialFn(ctx, deployment)
		if result.Database == nil {
			result.Database = markLocalDatabasePasswordVerified(deployment)
		}
	}
	if result.Database != nil && !alreadyRunning && (started || verificationPending) {
		// Probing first would miss a container caught between two restarts.
		if stopErr := stopFailedLocalRuntime(ctx, runtime, out, outErr); stopErr != nil {
			result.Database = errors.Join(result.Database, fmt.Errorf(
				"failed to stop the local runtime after its database did not start: %w",
				stopErr,
			))
		}
	}
	if removeErr := runtime.RemoveBootstrapPassword(); removeErr != nil {
		result.Database = errors.Join(result.Database, removeErr)
	}
	if result.Database != nil && alreadyRunning {
		result.Database = &LocalRuntimeLeftRunningError{Cause: result.Database}
	}

	return result
}

// startLocalRuntimeAndWait also reports whether the runtime itself came up, in
// which case a failure leaves it running.
func startLocalRuntimeAndWait(
	ctx context.Context,
	runtime localruntime.Runtime,
	localConfig localruntime.VMConfig,
	waitTimeoutSeconds int,
	out, outErr io.Writer,
) (DeploymentLifecycleResult, bool) {
	if err := runtime.Start(ctx, out, outErr, localConfig); err != nil {
		return DeploymentLifecycleResult{Database: diagnoseLocalFailure(ctx, runtime, err)}, false
	}

	endpoint, err := runtime.ReadEndpoints()
	if err != nil {
		return DeploymentLifecycleResult{Database: err}, true
	}

	return writeLocalRuntimeArtifactsAndWait(
		ctx, runtime, endpoint, waitTimeoutSeconds, out, outErr,
	), true
}

// Must run after the caller commits its workflow state: that write serialises a copy read
// before the restart, so an earlier activation would be overwritten.
func reconcileCustomSLCsAfterStart(ctx context.Context, deployment config.DeploymentDir) {
	if !isLocalDeployment(deployment) {
		return
	}
	if err := reconcileCustomSLCActivation(ctx, deployment); err != nil {
		slog.Warn("failed to activate a custom script language container", "error", err)
	}
}

// localRuntimeLiveness answers "is the local runtime running?", including the
// case where the probe cannot answer at all. That case must stay distinct from
// stopped: treating an unanswerable probe as stopped leaves a deployment in a
// state that blocks its own recovery.
type localRuntimeLiveness int

const (
	localRuntimeLivenessUnknown localRuntimeLiveness = iota
	localRuntimeStopped
	localRuntimeRunning
)

// probeLocalRuntimeLivenessWithCause asks the selected local runtime whether it
// is running, and returns why the liveness is unknown. It reports the same
// answer on every platform, so callers need no per-runtime knowledge to tell a
// clean failure from an indeterminate one.
func probeLocalRuntimeLivenessWithCause(
	ctx context.Context,
	deployment config.DeploymentDir,
) (localRuntimeLiveness, error) {
	if !isLocalDeployment(deployment) {
		return localRuntimeLivenessUnknown, nil
	}

	selectedRuntime, err := queryableLocalRuntime(ctx, deployment)
	if err != nil {
		return localRuntimeLivenessUnknown, err
	}

	runtimeStatus, err := selectedRuntime.Status(ctx)
	if err != nil {
		slog.Warn("could not determine local runtime status", "error", err)
		return localRuntimeLivenessUnknown, err
	}

	if runtimeStatus.Running {
		return localRuntimeRunning, nil
	}

	return localRuntimeStopped, nil
}

func queryableLocalRuntime(
	ctx context.Context,
	deployment config.DeploymentDir,
) (localruntime.Runtime, error) {
	selectedRuntime, err := newLocalRuntime(ctx, deployment)
	if err != nil {
		slog.Warn("could not select local runtime to probe its status", "error", err)
		return nil, err
	}
	// Make the runtime observable first. A Podman machine stopped outside the
	// launcher leaves Status unable to answer, and a swallowed status error
	// used to leave the stale "running" state in place - which then blocked
	// the very start that would have restarted the machine. Best-effort: if
	// this fails, Status is still worth attempting.
	if err := selectedRuntime.EnsureQueryable(ctx, os.Stderr, os.Stderr); err != nil {
		slog.Warn("could not make local runtime queryable", "error", err)
	}

	return selectedRuntime, nil
}

// stopLocalRuntimeAfterFailure stops a local runtime left running by a failed
// lifecycle operation, so the state the launcher records and the machine the
// user retries against agree. A runtime that cannot say whether it is active is
// left alone, and its error is only returned when its host does not answer.
func stopLocalRuntimeAfterFailure(
	ctx context.Context,
	deployment config.DeploymentDir,
) error {
	selectedRuntime, err := queryableLocalRuntime(ctx, deployment)
	if err != nil {
		return nil //nolint:nilerr // logged; without a runtime nothing can be stopped
	}
	active, err := selectedRuntime.Active(ctx)
	if err != nil {
		slog.Warn("could not determine local runtime status", "error", err)
		if errors.Is(err, localruntime.ErrContainerHostUnreachable) {
			return err
		}

		return nil
	}
	if !active {
		return nil
	}

	return stopFailedLocalRuntime(ctx, selectedRuntime, os.Stderr, os.Stderr)
}

func stopFailedLocalRuntime(
	ctx context.Context,
	runtime localruntime.Runtime,
	out, outErr io.Writer,
) error {
	failures, sidecarErr := cleanupRuntimeSidecars(ctx, runtime)

	return errors.Join(
		runtime.Stop(ctx, out, outErr),
		sidecarErr,
		joinSidecarFailures(failures),
	)
}

// reconcileLocalVMState corrects stale workflow state after an unclean local
// runtime shutdown. The historical name is retained for compatibility with callers.
//
// Only reconciles Running→Stopped. Stopped→Running is not corrected, as a VM
// running outside the launcher's knowledge is an externally-caused inconsistency
// that should surface as an error rather than be silently accepted.
//
// Errors from the runtime status check are logged and swallowed; reconciliation is
// best-effort and must not block the caller's primary operation. The exception is
// an unreachable container host: the deployment may still run there, and no
// lifecycle operation can succeed until it answers.
// The caller must already hold the exclusive deployment lock.
func reconcileLocalVMState(
	ctx context.Context,
	exasolState *config.ExasolPersonalState,
	deployment config.DeploymentDir,
) error {
	if !isLocalDeployment(deployment) {
		return nil
	}

	workflowState, err := exasolState.GetWorkflowState()
	if err != nil {
		slog.Debug("could not read workflow state during reconciliation", "error", err)
		return nil
	}

	if _, ok := workflowState.(*config.WorkflowStateRunning); !ok {
		return nil
	}

	liveness, err := probeLocalRuntimeLivenessWithCause(ctx, deployment)
	if errors.Is(err, localruntime.ErrContainerHostUnreachable) {
		return err
	}
	if liveness != localRuntimeStopped {
		return nil
	}

	slog.Info("local database is not running; correcting workflow state to stopped")

	return exasolState.SetWorkflowStateAndWrite(&config.WorkflowStateStopped{}, deployment)
}

// LocalDeploymentRunning reports whether any part of a local deployment runs,
// including a virtual machine without its database. It returns an error when it
// cannot tell, unlike isLocalDeploymentRunning, which reports false.
func LocalDeploymentRunning(ctx context.Context, deployment config.DeploymentDir) (bool, error) {
	if !isLocalDeployment(deployment) {
		return false, nil
	}
	runtime, err := newLocalRuntime(ctx, deployment)
	if err != nil {
		return false, err
	}

	return runtime.Active(ctx)
}

func isLocalDeployment(deployment config.DeploymentDir) bool {
	manifest, err := config.ReadInfrastructureManifest(deployment)
	if err != nil {
		return false
	}

	kind, err := resolveBackendKind(manifest)

	return err == nil && kind == backendTypeLocal
}

func stopLocalRuntime(
	ctx context.Context,
	runtime localruntime.Runtime,
	out, outErr io.Writer,
) DeploymentLifecycleResult {
	failures, sidecarErr := cleanupRuntimeSidecars(ctx, runtime)
	result := DeploymentLifecycleResult{Sidecars: failures, SidecarReconciliation: sidecarErr}
	if err := runtime.Stop(ctx, out, outErr); err != nil {
		result.Database = err

		return result
	}
	result.Database = updateLocalDeploymentArtifactState(runtime.Deployment(), StatusStopped)

	return result
}

func destroyLocalRuntime(
	ctx context.Context,
	runtime localruntime.Runtime,
	out, outErr io.Writer,
) error {
	failures, sidecarErr := cleanupRuntimeSidecars(ctx, runtime)
	sidecarErr = errors.Join(sidecarErr, joinSidecarFailures(failures))
	if err := runtime.Destroy(ctx, out, outErr); err != nil {
		return errors.Join(err, sidecarErr)
	}
	if sidecarErr != nil {
		return sidecarErr
	}

	return removeLocalDeploymentArtifacts(runtime.Deployment())
}

// removeLocalDeploymentArtifacts deletes the files a local deployment writes
// beside its runtime.
func removeLocalDeploymentArtifacts(deployment config.DeploymentDir) error {
	for _, path := range []string{
		deployment.NodeDetailsPath(),
		deployment.SecretsPath(),
		deployment.ConnectionInstructionsPath(),
		deployment.SidecarStatePath(),
	} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("failed to remove local deployment artifact %s: %w", path, err)
		}
	}

	return nil
}

func toLocalRuntimeConfig(
	deployment config.DeploymentDir,
	runtimeConfig localRuntimeConfig,
) (localruntime.VMConfig, error) {
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return localruntime.VMConfig{}, fmt.Errorf("failed to read local startup settings: %w", err)
	}
	versionDetails := GetVersionCheckDetails(deployment)
	versionCheck := localinstall.VersionCheckConfig{
		Enabled:         state.VersionCheckEnabled,
		URL:             versionDetails.URL,
		Identity:        strings.TrimSpace(state.ClusterIdentity),
		OperatingSystem: versionDetails.OperatingSystem,
	}
	if versionCheck.Enabled && versionCheck.Identity == "" {
		return localruntime.VMConfig{}, errors.New("deployment state is missing cluster identity")
	}

	totalSLCs := len(state.InstalledSLCs) + len(state.InstalledCustomSLCs)
	slcs := make([]localinstall.SLCConfig, 0, totalSLCs)
	for _, installed := range state.InstalledSLCs {
		slcs = appendOfficialSLCConfigs(slcs, installed)
	}
	for _, installed := range state.InstalledCustomSLCs {
		slcs = append(slcs, localinstall.SLCConfig{
			Image:   installed.Image,
			Target:  installed.Target,
			Package: installed.Package,
		})
	}

	return localruntime.VMConfig{
		Ports:        runtimeConfig.ports,
		VersionCheck: versionCheck,
		SLCs:         slcs,
		CPUCount:     runtimeConfig.cpuCount,
		MemoryMB:     runtimeConfig.memoryMB,
		DataSizeGB:   runtimeConfig.dataSizeGB,
	}, nil
}

func appendOfficialSLCConfigs(
	configs []localinstall.SLCConfig,
	installed config.InstalledSLC,
) []localinstall.SLCConfig {
	configs = append(configs, localinstall.SLCConfig{
		Image:  installed.Image,
		Target: installed.Target,
	})
	if isJavaSLC(installed) {
		configs = append(configs, localinstall.SLCConfig{
			Image:  installed.Image,
			Target: currentJavaMountTarget,
		})
	}

	return configs
}

func isJavaSLC(installed config.InstalledSLC) bool {
	for _, alias := range installed.Aliases {
		if strings.EqualFold(alias, "JAVA") {
			return true
		}
	}

	return false
}

func writeLocalRuntimeArtifactsAndWait(
	ctx context.Context,
	runtime localruntime.Runtime,
	endpoint *localruntime.VMRuntimeEndpoint,
	waitTimeoutSeconds int,
	out, outErr io.Writer,
) DeploymentLifecycleResult {
	if err := writeLocalDeploymentArtifacts(runtime.Deployment(), endpoint); err != nil {
		return DeploymentLifecycleResult{Database: err}
	}
	failures, sidecarErr := reconcileRuntimeSidecars(ctx, runtime)
	result := DeploymentLifecycleResult{Sidecars: failures, SidecarReconciliation: sidecarErr}
	if os.Getenv(localSkipDatabaseWaitEnv) != "" {
		return result
	}

	waitTimeoutSeconds = boundedLocalDatabaseStartedTimeout(waitTimeoutSeconds)
	result.Database = waitForLocalDatabaseAndSync(
		ctx,
		runtime,
		waitTimeoutSeconds,
		out,
		outErr,
		WaitForLocalDatabaseStarted,
	)

	return result
}

func boundedLocalDatabaseStartedTimeout(waitTimeoutSeconds int) int {
	if waitTimeoutSeconds <= 0 || waitTimeoutSeconds > LocalDatabaseStartedDefaultTimeoutSeconds {
		return LocalDatabaseStartedDefaultTimeoutSeconds
	}

	return waitTimeoutSeconds
}

func waitForLocalDatabaseAndSync(
	ctx context.Context,
	runtime localruntime.Runtime,
	waitTimeoutSeconds int,
	out, outErr io.Writer,
	waitForDatabase func(context.Context, localruntime.Runtime) error,
) error {
	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(waitTimeoutSeconds)*time.Second)
	defer cancel()

	if err := waitForDatabase(waitCtx, runtime); err != nil {
		return err
	}

	return runtime.WorkaroundNanoStartupDurability(ctx, out, outErr)
}

func writeLocalDeploymentArtifacts(
	deployment config.DeploymentDir,
	endpoint *localruntime.VMRuntimeEndpoint,
) error {
	if endpoint == nil {
		return errors.New("local runtime endpoint state is required")
	}
	if endpoint.DBPort <= 0 || endpoint.DBPort > 65535 {
		return fmt.Errorf("local runtime database port is invalid: %d", endpoint.DBPort)
	}
	username := localDBUser
	if saved, err := config.ReadDeploymentInfo(deployment); err == nil && saved.Connection != nil {
		if existing := strings.TrimSpace(saved.Connection.Username); existing != "" {
			username = existing
		}
	}

	deploymentID := "local"
	if launcherState, err := config.ReadExasolPersonalState(deployment); err == nil {
		if strings.TrimSpace(launcherState.DeploymentId) != "" {
			deploymentID = launcherState.DeploymentId
		}
	}

	info := &config.DeploymentInfo{
		Backend:         localDeploymentBackend,
		DeploymentId:    deploymentID,
		DeploymentState: StatusRunning,
		ClusterSize:     1,
		ClusterState:    StatusRunning,
		InstanceType:    "exasol-local",
		Connection: &config.DeploymentConnection{
			Host:                       localDeploymentPublicHost,
			DisplayHost:                localDeploymentPublicHost,
			PublicIp:                   localDeploymentPublicHost,
			DBPort:                     endpoint.DBPort,
			Username:                   username,
			InsecureSkipCertValidation: true,
			ShellSupported:             endpoint.ShellSupported,
		},
	}
	if err := config.WriteDeploymentInfo(deployment.Root(), info); err != nil {
		return err
	}

	return ensureLocalSecrets(deployment)
}

// ensureLocalSecrets keeps a stored database password, because it must keep
// matching the one the database was initialized with. A missing, unreadable, or
// empty credential is replaced with the local default only for deployments
// whose password was not generated.
func ensureLocalSecrets(deployment config.DeploymentDir) error {
	_, err := os.Stat(deployment.SecretsPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to inspect local secrets file: %w", err)
	}
	if err == nil {
		secrets, readErr := config.ReadSecrets(deployment)
		if readErr == nil && secrets.DbPassword != "" {
			return nil
		}
	}
	generated, err := localDatabasePasswordGenerated(deployment)
	if err != nil {
		return err
	}
	if generated {
		return fmt.Errorf(
			"%w; restore %s from a backup, or run `exasol destroy` and then "+
				"`exasol deploy` to recreate the deployment, which deletes its data",
			errLocalGeneratedSecretsUnavailable,
			deployment.SecretsPath(),
		)
	}
	slog.Warn("writing the default credential to a missing or unusable local secrets file",
		"path", deployment.SecretsPath())

	return config.WriteSecrets(deployment.Root(), &config.Secrets{
		DbPassword: localDBPassword,
	})
}

func updateLocalDeploymentArtifactState(deployment config.DeploymentDir, state string) error {
	info, err := config.ReadDeploymentInfo(deployment)
	if err != nil {
		return fmt.Errorf("failed to read local deployment info after state change: %w", err)
	}

	info.DeploymentState = state
	info.ClusterState = state

	return config.WriteDeploymentInfo(deployment.Root(), info)
}
