// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package localruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/blang/semver/v4"
	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localinstall"
	"github.com/exasol/exasol-personal/internal/localports"
	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/sidecar"
	"github.com/exasol/exasol-personal/internal/util"
)

const (
	vmPIDFileName      = "vm.pid"
	stopPollInterval   = 500 * time.Millisecond
	stopTimeout        = 90 * time.Second
	lateStopTimeout    = 10 * time.Second
	guestProbeInterval = time.Second
	guestProbeTimeout  = 10 * time.Second
	dirMode            = 0o750
	markerFileMode     = 0o600
	executableFileMode = 0o700
	artifactFileMode   = 0o640
	maxTCPPort         = 65535
	minimumRunnerMajor = 2

	vmNanoDataDir          = "/var/lib/exa"
	nanoArtifactDirName    = "resources"
	nanoArtifactFileName   = "nano.tar"
	legacyNanoContainer    = "exasol-local-db"
	forwardDatabaseService = "db"

	// Internal escape hatch for development with runners that do not report semver.
	forceRunnerReconciliationEnv = "EXASOL_LOCAL_FORCE_RUNNER_RECONCILIATION"
	// Internal escape hatch for local runner integration tests and development.
	runnerOverridePathEnv       = "EXASOL_LOCAL_RUNNER_OVERRIDE_PATH"
	exasolLocalRunnerResourceID = "exasol-local-runner"
)

const containerShellScript = `set -eu
container_name=$1
if ! podman container exists "$container_name"; then
    printf 'Exasol Local database container not found\n' >&2
    podman ps -a >&2
    exit 125
fi
rootfs=$(podman mount "$container_name")
pid=$(podman inspect "$container_name" --format '{{.State.Pid}}')
printf 'Nano does not include a shell; using the VM shell from the container rootfs.\n'
printf 'Container rootfs: %s\n' "$rootfs"
cd "$rootfs"
if [ -n "$pid" ] && [ "$pid" != 0 ]; then
    exec nsenter --target "$pid" --uts --ipc --net /bin/sh
fi
exec /bin/sh`

//nolint:tagliatelle // Runner state JSON keys are defined by the runner contract.
type runnerForwardState struct {
	HostIP    string `json:"host_ip"`
	GuestPort int    `json:"guest_port"`
	HostPort  int    `json:"host_port"`
}

//nolint:tagliatelle // Runner state JSON keys are defined by the runner contract.
type runnerState struct {
	VMName    string                        `json:"vm_name"`
	CPUCount  string                        `json:"cpu_count"`
	RAMSize   string                        `json:"ram_size"`
	PID       string                        `json:"pid"`
	SharedDir string                        `json:"shared_dir"`
	Forwards  map[string]runnerForwardState `json:"forwards"`
}

type MacVMRuntime struct {
	deployment       config.DeploymentDir
	paths            vmRuntimePaths
	resolver         *resource.Resolver
	endpoint         *RuntimeEndpoint
	keptRunning      bool
	probeTimeout     time.Duration
	installFactory   func(string) (localinstall.LocalInstall, error)
	migrationFactory func(localinstall.ExecutionEnvironment) macDataMigrator
}

type macDataMigrator interface {
	prepare(ctx context.Context, out, outErr io.Writer, stopNano func() error) error
	finalize(ctx context.Context, out, outErr io.Writer) error
}

// NewMacVMRuntime: a nil resolver is valid until an operation invokes the runner.
func NewMacVMRuntime(
	deployment config.DeploymentDir,
	resolver *resource.Resolver,
) *MacVMRuntime {
	return &MacVMRuntime{
		deployment: deployment,
		paths:      newVMRuntimePaths(deployment),
		resolver:   resolver,

		probeTimeout: guestProbeTimeout,
	}
}

func (runtime *MacVMRuntime) Deployment() config.DeploymentDir {
	return runtime.deployment
}

// Prepare initializes the local runtime without starting the VM.
//
// The macOS runtime needs no approval-gated host changes: Podman ships
// inside the managed VM, so nothing outside the deployment is touched.
func (runtime *MacVMRuntime) Prepare(
	ctx context.Context, out, outErr io.Writer, _ PrepareOptions,
) error {
	if err := os.MkdirAll(runtime.paths.WorkDir, dirMode); err != nil {
		return fmt.Errorf("failed to create local runtime directory: %w", err)
	}
	if err := ensureMacHostDataLink(runtime.paths); err != nil {
		return err
	}
	// The guest is neither replaced nor restarted under a running VM.
	running, err := runtime.databaseAlreadyRunning(ctx)
	if err != nil || running {
		return err
	}
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return err
	}
	reconciliation, err := runtime.reconcileRunnerVersion(ctx, runnerPath)
	if err != nil {
		return err
	}
	if err := runtime.initializeVM(
		ctx, runnerPath, reconciliation.GuestStale, out, outErr,
	); err != nil {
		return err
	}
	if !reconciliation.Recordable {
		return nil
	}

	// Recording only now leaves an interrupted replacement visible as a
	// mismatch, so the next start retries it.
	return writeRunnerVersionMarker(
		runtime.paths.RunnerVersionMarkerPath, reconciliation.Version,
	)
}

func ensureMacHostDataLink(paths vmRuntimePaths) error {
	wantTarget := filepath.Join(sharedDirName, nanoDataDirName)
	info, err := os.Lstat(paths.HostNanoDataDir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Symlink(wantTarget, paths.HostNanoDataDir); err != nil {
			return fmt.Errorf("failed to create host Nano data link: %w", err)
		}

		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to inspect host Nano data path: %w", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf(
			"host Nano data path %s already exists and is not the managed symlink to %s",
			paths.HostNanoDataDir,
			wantTarget,
		)
	}
	target, err := os.Readlink(paths.HostNanoDataDir)
	if err != nil {
		return fmt.Errorf("failed to read host Nano data link: %w", err)
	}
	if target != wantTarget {
		return fmt.Errorf(
			"host Nano data path %s points to %s instead of the managed target %s",
			paths.HostNanoDataDir,
			target,
			wantTarget,
		)
	}

	return nil
}

func (runtime *MacVMRuntime) Start(
	ctx context.Context,
	out, outErr io.Writer,
	runtimeConfig VMConfig,
) error {
	hostDBPort, err := resolveMacHostDBPort(runtimeConfig.Ports)
	if err != nil {
		return err
	}
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return err
	}
	if _, err := runtime.reconcileRunnerVersion(ctx, runnerPath); err != nil {
		return err
	}
	running, err := runtime.databaseAlreadyRunning(ctx)
	if _, leftover := errors.AsType[*LeftoverVMError](err); running || leftover {
		runtime.keptRunning = true
		if runtimeConfig.AlreadyRunning != nil {
			runtimeConfig.AlreadyRunning()
		}
		if leftover {
			return err
		}

		return runtime.requireRunningPort(hostDBPort)
	}
	if err != nil {
		slog.Debug("could not check for a running local VM before starting", "error", err)
	}
	runtime.keptRunning = false

	args := []string{
		"start",
		"--forward", fmt.Sprintf("%s:%d:%d", forwardDatabaseService, nanoDBPort, hostDBPort),
		strconv.Itoa(runtimeConfig.CPUCount),
		strconv.Itoa(runtimeConfig.MemoryMB),
		strconv.Itoa(runtimeConfig.DataSizeGB),
	}
	if err := runtime.runnerCommand(ctx, runnerPath, args, out, outErr); err != nil {
		if runnerReportedEndpoint(runtime) {
			return err
		}
		failure := localports.ClassifyBindFailure(
			forwardDatabaseService,
			hostDBPort,
			err,
			err.Error(),
		)
		if _, unavailable := localports.AsUnavailable(failure); unavailable {
			if stopErr := runtime.stopVM(ctx, runnerPath, out, outErr); stopErr != nil {
				return errors.Join(
					err,
					fmt.Errorf("failed to stop VM after startup failure: %w", stopErr),
				)
			}
		}

		return failure
	}

	state, err := readRunnerState(runtime.paths.StatePath)
	if err != nil {
		return runtime.stopAfterStartFailure(ctx, runnerPath, out, outErr, err)
	}
	endpoint, err := runtimeEndpointFromRunnerState(state)
	if err != nil {
		return runtime.stopAfterStartFailure(ctx, runnerPath, out, outErr, err)
	}
	if endpoint.DBPort != hostDBPort {
		return runtime.stopAfterStartFailure(
			ctx,
			runnerPath,
			out,
			outErr,
			fmt.Errorf(
				"local VM reported database port %d, expected configured port %d",
				endpoint.DBPort,
				hostDBPort,
			),
		)
	}
	install, err := runtime.install(runnerPath)
	if err != nil {
		return runtime.stopAfterStartFailure(ctx, runnerPath, out, outErr, err)
	}
	migration := runtime.dataMigration(runnerPath)
	if err := migration.prepare(ctx, out, outErr, func() error {
		return install.Stop(ctx, out, outErr)
	}); err != nil {
		return runtime.stopAfterStartFailure(ctx, runnerPath, out, outErr, err)
	}
	startConfig := localinstall.StartConfig{
		ContainerDBPort:      nanoDBPort,
		DataDir:              vmSharedNanoDataDir,
		VersionCheck:         runtimeConfig.VersionCheck,
		SLCs:                 runtimeConfig.SLCs,
		LegacyContainerNames: []string{legacyNanoContainer},
		BootstrapDir:         vmSharedBootstrapDir,
		InitialPassword:      runtimeConfig.InitialPassword,
	}
	if err := install.Start(ctx, out, outErr, startConfig); err != nil {
		return runtime.stopAfterStartFailure(ctx, runnerPath, out, outErr, err)
	}

	runtime.endpoint = endpoint

	return nil
}

func runnerReportedEndpoint(runtime *MacVMRuntime) bool {
	state, err := readRunnerState(runtime.paths.StatePath)
	if err != nil {
		return false
	}
	_, err = runtimeEndpointFromRunnerState(state)

	return err == nil
}

func (runtime *MacVMRuntime) ReadEndpoints() (*VMRuntimeEndpoint, error) {
	if runtime.endpoint != nil {
		return &VMRuntimeEndpoint{RuntimeEndpoint: *runtime.endpoint}, nil
	}
	state, err := readRunnerState(runtime.paths.StatePath)
	if err != nil {
		return nil, err
	}
	endpoint, err := runtimeEndpointFromRunnerState(state)
	if err != nil {
		return nil, err
	}
	runtime.endpoint = endpoint

	return &VMRuntimeEndpoint{RuntimeEndpoint: *endpoint}, nil
}

// EnsureQueryable is a no-op for the VM runtime. Its runner is a host-side
// binary that reports VM state whether or not the VM is running, so Status
// can always answer and nothing has to be started to observe it.
func (*MacVMRuntime) EnsureQueryable(context.Context, io.Writer, io.Writer) error {
	return nil
}

func (runtime *MacVMRuntime) Status(ctx context.Context) (*RuntimeStatus, error) {
	vmStatus, err := runnerCommandJSON[RuntimeStatus](ctx, runtime, "status")
	if err != nil || !vmStatus.Running {
		return vmStatus, err
	}
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return nil, err
	}
	install, err := runtime.install(runnerPath)
	if err != nil {
		return nil, err
	}
	// A hung guest accepts the command without ever answering it.
	ctx, cancel := context.WithTimeout(ctx, runtime.probeTimeout)
	defer cancel()
	installStatus, err := install.Status(ctx, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect Nano in the local VM: %w", err)
	}

	return &RuntimeStatus{Running: installStatus.Running}, nil
}

func (runtime *MacVMRuntime) Active(ctx context.Context) (bool, error) {
	vmStatus, err := runnerCommandJSON[RuntimeStatus](ctx, runtime, "status")
	if err != nil {
		return false, err
	}

	return vmStatus.Running, nil
}

func (runtime *MacVMRuntime) DatabaseReport(
	ctx context.Context,
) (*localinstall.ContainerReport, error) {
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return nil, err
	}
	install, err := runtime.install(runnerPath)
	if err != nil {
		return nil, err
	}

	return install.Report(ctx)
}

func (runtime *MacVMRuntime) HealthCheck(ctx context.Context) (*HealthCheckResult, error) {
	return runnerCommandJSON[HealthCheckResult](ctx, runtime, "health-check")
}

func (runtime *MacVMRuntime) OpenHostShell(
	ctx context.Context,
	command []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) error {
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return err
	}

	args := []string{"run"}
	if len(command) > 0 {
		args = append(args, "--")
		args = append(args, command...)
	}

	return runtime.runInteractiveRunnerCommand(ctx, runnerPath, args, stdin, stdout, stderr)
}

func (runtime *MacVMRuntime) OpenContainerShell(
	ctx context.Context,
	stdin io.Reader,
	stdout, stderr io.Writer,
) error {
	containerName, err := localinstall.ContainerName(runtime.deployment)
	if err != nil {
		return err
	}
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return err
	}

	return runtime.runInteractiveRunnerCommand(
		ctx,
		runnerPath,
		[]string{
			"run", "--tty", "--", "sh", "-c", containerShellScript, "sh", containerName,
		},
		stdin,
		stdout,
		stderr,
	)
}

func runnerCommandJSON[T any](
	ctx context.Context,
	runtime *MacVMRuntime,
	command string,
) (*T, error) {
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return nil, err
	}
	stdout, err := runtime.runnerCommandWithOutput(ctx, runnerPath, []string{command})
	if err != nil {
		return nil, err
	}

	var result T
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		return nil, fmt.Errorf("failed to parse local runner %s output: %w", command, err)
	}

	return &result, nil
}

func (runtime *MacVMRuntime) Stop(ctx context.Context, out, outErr io.Writer) error {
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return err
	}
	active, err := runtime.Active(ctx)
	if err != nil {
		return err
	}
	runtime.endpoint = nil
	if !active {
		return nil
	}
	if probeErr := runtime.waitForGuest(ctx, runnerPath); probeErr != nil {
		slog.Warn("the local VM of this deployment does not respond; shutting it down without "+
			"stopping the database first", "error", probeErr)

		return runtime.stopVM(ctx, runnerPath, out, outErr)
	}
	install, err := runtime.install(runnerPath)
	if err != nil {
		return err
	}
	if err := install.Stop(ctx, out, outErr); err != nil {
		slog.Warn("could not remove the database container, although the local VM of this "+
			"deployment responds; shutting down the VM anyway", "error", err)
	}

	return runtime.stopVM(ctx, runnerPath, out, outErr)
}

func (runtime *MacVMRuntime) Destroy(ctx context.Context, out, outErr io.Writer) error {
	if err := runtime.cleanupBeforeDestroy(ctx, out, outErr); err != nil {
		return err
	}
	if err := os.RemoveAll(runtime.paths.Root); err != nil {
		return fmt.Errorf("failed to remove local runtime files %s: %w", runtime.paths.Root, err)
	}

	return nil
}

func (runtime *MacVMRuntime) WorkaroundNanoStartupDurability(
	ctx context.Context,
	out, outErr io.Writer,
) error {
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return err
	}
	if runtime.keptRunning {
		// A container this command did not create may still use the legacy data.
		return newRunnerExecutionEnvironment(runnerPath, runtime.paths.WorkDir).
			Sync(ctx, out, outErr)
	}
	if err := runtime.dataMigration(runnerPath).finalize(ctx, out, outErr); err != nil {
		return fmt.Errorf("failed to finalize Nano data migration: %w", err)
	}

	return nil
}

// RemoveBootstrapPassword deletes the file through the host side of the
// shared directory, so it works while the VM is stopped.
func (runtime *MacVMRuntime) RemoveBootstrapPassword() error {
	return localinstall.RemoveHostBootstrapPassword(runtime.paths.SharedBootstrapDir)
}

func (runtime *MacVMRuntime) Sidecars(ctx context.Context) (*localinstall.SidecarRuntime, error) {
	owner, err := localinstall.ContainerName(runtime.deployment)
	if err != nil {
		return nil, err
	}
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return nil, err
	}
	envDir, err := newVMPathMapper(runtime.paths.SharedDir).
		Map(SidecarEnvDir(runtime.deployment))
	if err != nil {
		return nil, err
	}
	client, err := localinstall.NewContainerRuntime(
		localinstall.EnginePodman,
		newRunnerExecutionEnvironment(runnerPath, runtime.paths.WorkDir),
	)
	if err != nil {
		return nil, err
	}
	containers, err := localinstall.NewSidecarRuntime(client, owner, envDir)
	if err != nil {
		return nil, err
	}
	containers.PublishPort = func(port sidecar.Port) string {
		// The runner reaches the guest through its VM address, not guest loopback.
		return "0.0.0.0::" + strconv.Itoa(port.ContainerPort) + "/tcp"
	}

	return containers, nil
}

func (runtime *MacVMRuntime) SidecarHostRunning(ctx context.Context) (bool, error) {
	if _, err := os.Stat(runtime.paths.VMDir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}

		return false, err
	}
	status, err := runnerCommandJSON[RuntimeStatus](ctx, runtime, "status")
	if err != nil {
		return false, err
	}

	return status.Running, nil
}

func (runtime *MacVMRuntime) OpenPorts(
	ctx context.Context,
	ports []sidecar.PublishedPort,
) error {
	forwards := macForwards{
		read: runtime.readSidecarForwards,
		// The runner is only needed once a mapping actually changes, so a
		// deployment with nothing to publish needs no resource.
		update: func(ctx context.Context, args ...string) error {
			runnerPath, err := runtime.resolveRunnerPath(ctx)
			if err != nil {
				return err
			}
			if err := runtime.requireRunningVMFromRunner(ctx, runnerPath); err != nil {
				return err
			}

			return runtime.runnerCommand(
				ctx, runnerPath, append([]string{"forward"}, args...), nil, nil,
			)
		},
	}

	return forwards.open(ctx, ports)
}

func (runtime *MacVMRuntime) OpenedPorts(context.Context) ([]sidecar.PublishedPort, error) {
	return macForwards{read: runtime.readSidecarForwards}.opened()
}

// databaseAlreadyRunning reports whether an earlier command left the database
// up. A VM that runs without one is a LeftoverVMError.
func (runtime *MacVMRuntime) databaseAlreadyRunning(ctx context.Context) (bool, error) {
	if _, err := os.Stat(runtime.paths.VMDir); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	active, err := runtime.Active(ctx)
	if err != nil || !active {
		return false, err
	}
	status, err := runtime.Status(ctx)
	if err != nil {
		slog.Debug("could not check the database in the running local VM", "error", err)

		return false, &LeftoverVMError{Cause: err}
	}
	if !status.Running {
		return false, &LeftoverVMError{}
	}

	return true, nil
}

func (runtime *MacVMRuntime) requireRunningPort(hostDBPort int) error {
	endpoint, err := runtime.ReadEndpoints()
	if err != nil {
		return err
	}
	if endpoint.DBPort != hostDBPort {
		return fmt.Errorf(
			"the database is already running on port %d, but the deployment is configured "+
				"for port %d",
			endpoint.DBPort,
			hostDBPort,
		)
	}

	return nil
}

// waitForGuest retries, so that a short stall does not pass for a dead guest.
func (runtime *MacVMRuntime) waitForGuest(ctx context.Context, runnerPath string) error {
	ctx, cancel := context.WithTimeout(ctx, runtime.probeTimeout)
	defer cancel()
	environment := newRunnerExecutionEnvironment(runnerPath, runtime.paths.WorkDir)
	for {
		err := environment.Run(ctx, nil, nil, nil, "true")
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(guestProbeInterval):
		}
	}
}

func (runtime *MacVMRuntime) stopAfterStartFailure(
	ctx context.Context,
	runnerPath string,
	out, outErr io.Writer,
	startErr error,
) error {
	stopErr := runtime.stopVM(ctx, runnerPath, out, outErr)
	if stopErr != nil {
		return errors.Join(
			startErr,
			fmt.Errorf("failed to stop VM after startup failure: %w", stopErr),
		)
	}

	return startErr
}

func (runtime *MacVMRuntime) stopVM(
	ctx context.Context,
	runnerPath string,
	out, outErr io.Writer,
) error {
	if err := runtime.runnerCommand(
		ctx, runnerPath, []string{"stop"}, out, outErr,
	); err != nil {
		if runtime.stoppedLate(ctx) {
			return nil
		}

		return err
	}

	return runtime.waitForDaemonExit(ctx)
}

// stoppedLate covers a hung guest, whose forced shutdown takes about as long as
// the runner waits for it.
func (runtime *MacVMRuntime) stoppedLate(ctx context.Context) bool {
	waitCtx, cancel := context.WithTimeout(ctx, lateStopTimeout)
	defer cancel()
	if err := runtime.waitForDaemonExit(waitCtx); err != nil {
		return false
	}
	active, err := runtime.Active(ctx)

	return err == nil && !active
}

func (runtime *MacVMRuntime) cleanupBeforeDestroy(
	ctx context.Context,
	out, outErr io.Writer,
) error {
	if _, err := os.Stat(runtime.paths.VMDir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		return fmt.Errorf("failed to inspect local VM directory: %w", err)
	}
	runnerPath, err := runtime.resolveRunnerPath(ctx)
	if err != nil {
		return err
	}
	vmStatus, err := runnerCommandJSON[RuntimeStatus](ctx, runtime, "status")
	if err != nil {
		return err
	}
	if !vmStatus.Running {
		return nil
	}
	install, err := runtime.install(runnerPath)
	if err != nil {
		return err
	}
	if err := install.Destroy(ctx, out, outErr); err != nil {
		return fmt.Errorf("failed to remove Nano before destroying the VM: %w", err)
	}

	return runtime.stopVM(ctx, runnerPath, out, outErr)
}

func (runtime *MacVMRuntime) install(
	runnerPath string,
) (localinstall.LocalInstall, error) {
	if runtime.installFactory != nil {
		return runtime.installFactory(runnerPath)
	}
	mapper := newVMPathMapper(runtime.paths.SharedDir)
	slcStagingDir, err := mapper.Map(SLCStagingDir(runtime.deployment))
	if err != nil {
		return nil, err
	}
	slcStatusPath, err := mapper.Map(SLCStatusPath(runtime.deployment))
	if err != nil {
		return nil, err
	}
	resolveImage := func(ctx context.Context) (localinstall.RuntimePath, error) {
		sourcePath, err := localinstall.ResolveNanoImage(ctx, runtime.resolver)
		if err != nil {
			return localinstall.RuntimePath{}, err
		}
		hostPath := filepath.Join(
			runtime.paths.SharedDir,
			nanoArtifactDirName,
			nanoArtifactFileName,
		)
		if err := materializeFileAtomically(sourcePath, hostPath); err != nil {
			return localinstall.RuntimePath{}, fmt.Errorf(
				"failed to stage Nano image for VM: %w", err,
			)
		}

		return mapper.Map(hostPath)
	}

	environment := newRunnerExecutionEnvironment(runnerPath, runtime.paths.WorkDir)
	client, err := localinstall.NewContainerRuntime(localinstall.EnginePodman, environment)
	if err != nil {
		return nil, err
	}

	return localinstall.NewNanoInstall(
		runtime.deployment,
		environment,
		resolveImage,
		slcStagingDir,
		slcStatusPath,
		client,
	), nil
}

func (runtime *MacVMRuntime) dataMigration(runnerPath string) macDataMigrator {
	environment := newRunnerExecutionEnvironment(runnerPath, runtime.paths.WorkDir)
	if runtime.migrationFactory != nil {
		return runtime.migrationFactory(environment)
	}

	return newMacDataMigration(environment)
}

func materializeFileAtomically(sourcePath, targetPath string) error {
	source, err := os.Open(sourcePath) //nolint:gosec // resource path
	if err != nil {
		return fmt.Errorf("failed to open source artifact %s: %w", sourcePath, err)
	}
	defer func() { _ = source.Close() }()
	sourceInfo, err := source.Stat()
	if err != nil {
		return fmt.Errorf("failed to inspect source artifact %s: %w", sourcePath, err)
	}
	if sourceInfo.IsDir() {
		return fmt.Errorf("source artifact is a directory: %s", sourcePath)
	}
	if targetInfo, statErr := os.Stat(targetPath); statErr == nil &&
		targetInfo.Size() == sourceInfo.Size() &&
		targetInfo.ModTime().Equal(sourceInfo.ModTime()) &&
		targetInfo.Mode().Perm() == artifactFileMode {
		return nil
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("failed to inspect staged artifact %s: %w", targetPath, statErr)
	}

	directory := filepath.Dir(targetPath)
	if err := os.MkdirAll(directory, dirMode); err != nil {
		return fmt.Errorf("failed to create resource directory %s: %w", directory, err)
	}
	temporary, err := os.CreateTemp(directory, ".nano-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create staged artifact: %w", err)
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()

	if _, err := io.Copy(temporary, source); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("failed to copy Nano image: %w", err)
	}
	if err := temporary.Chmod(artifactFileMode); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("failed to set staged Nano image permissions: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("failed to sync staged Nano image: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("failed to close staged Nano image: %w", err)
	}
	if err := os.Chtimes(temporaryPath, sourceInfo.ModTime(), sourceInfo.ModTime()); err != nil {
		return fmt.Errorf("failed to preserve staged Nano image timestamp: %w", err)
	}
	if err := os.Rename(temporaryPath, targetPath); err != nil {
		return fmt.Errorf("failed to replace staged Nano image %s: %w", targetPath, err)
	}

	return nil
}

func resolveMacHostDBPort(ports string) (int, error) {
	return resolveHostPodmanDBPort(ports)
}

func runtimeEndpointFromRunnerState(state *runnerState) (*RuntimeEndpoint, error) {
	if state == nil {
		return nil, errors.New("local VM state is missing")
	}
	forward, exists := state.Forwards[forwardDatabaseService]
	if !exists {
		return nil, errors.New("local VM state is missing the database forward")
	}
	if forward.GuestPort != nanoDBPort {
		return nil, fmt.Errorf(
			"local VM state contains database guest port %d, expected %d",
			forward.GuestPort,
			nanoDBPort,
		)
	}
	if err := validatePort("database", forward.HostPort); err != nil {
		return nil, err
	}

	return &RuntimeEndpoint{DBPort: forward.HostPort, ShellSupported: true}, nil
}

func (runtime *MacVMRuntime) resolveRunnerPath(ctx context.Context) (string, error) {
	if override := strings.TrimSpace(os.Getenv(runnerOverridePathEnv)); override != "" {
		return override, nil
	}
	if runtime.resolver == nil {
		return "", errors.New("local runner artifact resolver is required")
	}

	return runtime.resolver.Resolve(ctx, exasolLocalRunnerResourceID)
}

func (runtime *MacVMRuntime) initializeVM(
	ctx context.Context,
	runnerPath string,
	guestStale bool,
	out, outErr io.Writer,
) error {
	initialized := true
	if _, err := os.Stat(runtime.paths.VMDir); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("failed to inspect local VM directory: %w", err)
		}
		initialized = false
	}
	if initialized {
		if !guestStale {
			return nil
		}
		slog.Info("replacing the local VM guest to match the resolved runner")
	}

	return runtime.runnerCommand(ctx, runnerPath, []string{"init"}, out, outErr)
}

// Live forwards are served by the VM daemon, which keeps running the runner
// that started it until the next start replaces it.
func (runtime *MacVMRuntime) requireRunningVMFromRunner(
	ctx context.Context,
	runnerPath string,
) error {
	resolvedVersion, err := readRunnerVersion(ctx, runnerPath)
	if err != nil {
		return fmt.Errorf("resolved local runner does not report a valid version: %w", err)
	}
	recordedVersion, recorded := runtime.recordedRunnerVersion()
	if recorded && recordedVersion.EQ(resolvedVersion) {
		return nil
	}
	started := "an unknown local runner"
	if recorded {
		started = "local runner " + recordedVersion.String()
	}

	return fmt.Errorf(
		"the running local VM was started by %s and cannot publish ports "+
			"through local runner %s; restart the deployment with "+
			"'exasol stop' and 'exasol start', then retry",
		started, resolvedVersion,
	)
}

// runnerReconciliation reports what the version check learned, so the guest can
// be replaced before the resolved version is recorded.
type runnerReconciliation struct {
	Version    semver.Version
	Recordable bool
	GuestStale bool
}

// reconcileRunnerVersion enforces the VM-only v2 contract and compares the
// resolved runner against the one that produced this deployment's guest.
func (runtime *MacVMRuntime) reconcileRunnerVersion(
	ctx context.Context,
	runnerPath string,
) (runnerReconciliation, error) {
	resolvedVersion, err := readRunnerVersion(ctx, runnerPath)
	forceReconciliation := strings.TrimSpace(os.Getenv(forceRunnerReconciliationEnv)) == "1"
	if err != nil {
		if forceReconciliation {
			slog.Warn(
				"forced local runner reconciliation without version compatibility checks",
				"environmentVariable", forceRunnerReconciliationEnv,
				"versionError", err,
			)

			return runnerReconciliation{}, nil
		}

		return runnerReconciliation{}, fmt.Errorf(
			"resolved local runner does not report a valid version: %w", err,
		)
	}
	if resolvedVersion.Major < minimumRunnerMajor {
		return runnerReconciliation{}, fmt.Errorf(
			"resolved local runner %s uses the legacy application-owning contract; "+
				"version 2 or newer is required",
			resolvedVersion,
		)
	}

	reconciliation := runnerReconciliation{Version: resolvedVersion, Recordable: true}
	markerVersion, recorded := runtime.recordedRunnerVersion()
	if !recorded {
		// Unknown provenance is replaced rather than trusted.
		reconciliation.GuestStale = true

		return reconciliation, nil
	}

	switch {
	case markerVersion.Major != resolvedVersion.Major:
		slog.Warn(
			"resolved local runner major version differs from this deployment's recorded version",
			"recordedVersion", markerVersion,
			"resolvedVersion", resolvedVersion,
		)
	case resolvedVersion.LT(markerVersion):
		slog.Warn(
			"resolved local runner is older than this deployment's recorded version",
			"recordedVersion", markerVersion,
			"resolvedVersion", resolvedVersion,
		)
	case resolvedVersion.GT(markerVersion):
		slog.Info(
			"resolved local runner is newer than this deployment's recorded version",
			"recordedVersion", markerVersion,
			"resolvedVersion", resolvedVersion,
		)
	default:
		// Identical versions require no diagnostic message.
	}
	reconciliation.GuestStale = !resolvedVersion.EQ(markerVersion)

	return reconciliation, nil
}

// A deployment predating version tracking carries no record, which for deciding
// whether to trust its guest is the same as a record that cannot be read.
func (runtime *MacVMRuntime) recordedRunnerVersion() (semver.Version, bool) {
	version, err := readRunnerVersionMarker(runtime.paths.RunnerVersionMarkerPath)
	if err != nil {
		slog.Debug(
			"no usable local runner version recorded for this deployment", "error", err,
		)

		return semver.Version{}, false
	}

	return version, true
}

func readRunnerVersion(ctx context.Context, runnerPath string) (semver.Version, error) {
	cmd := exec.CommandContext(ctx, runnerPath, "version")
	cmd.Dir = filepath.Dir(runnerPath)
	output, err := cmd.Output()
	if err != nil {
		return semver.Version{}, fmt.Errorf("runner version command failed: %w", err)
	}

	version, err := semver.ParseTolerant(strings.TrimSpace(string(output)))
	if err != nil {
		return semver.Version{}, fmt.Errorf(
			"invalid runner version %q: %w",
			strings.TrimSpace(string(output)),
			err,
		)
	}

	return version, nil
}

//nolint:tagliatelle // Marker file schema is ours; keeping it a single lowercase field.
type runnerVersionMarker struct {
	Version string `json:"version"`
}

func readRunnerVersionMarker(path string) (semver.Version, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return semver.Version{}, err
	}

	var marker runnerVersionMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		return semver.Version{}, fmt.Errorf("invalid local runner version marker: %w", err)
	}

	return semver.ParseTolerant(strings.TrimSpace(marker.Version))
}

func writeRunnerVersionMarker(path string, version semver.Version) error {
	data, err := json.Marshal(runnerVersionMarker{Version: version.String()})
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, markerFileMode)
}

func (runtime *MacVMRuntime) runnerCommandWithOutput(
	ctx context.Context,
	runnerPath string,
	args []string,
) (string, error) {
	return runtime.runRunnerCommand(ctx, runnerPath, args, nil, nil)
}

func (runtime *MacVMRuntime) runnerCommand(
	ctx context.Context,
	runnerPath string,
	args []string,
	out, outErr io.Writer,
) error {
	_, err := runtime.runRunnerCommand(ctx, runnerPath, args, out, outErr)

	return err
}

func (runtime *MacVMRuntime) runRunnerCommand(
	ctx context.Context,
	runnerPath string,
	args []string,
	out, outErr io.Writer,
) (string, error) {
	if len(args) == 0 {
		return "", errors.New("local runner command is empty")
	}

	cmd := exec.CommandContext(ctx, runnerPath, args...)
	cmd.Dir = runtime.paths.WorkDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = util.CombineWriters(&stdout, out)
	cmd.Stderr = util.CombineWriters(&stderr, outErr)
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stdout.String() + "\n" + stderr.String())
		if detail != "" {
			return "", fmt.Errorf("local runner command %q failed: %w\n%s", args[0], err, detail)
		}

		return "", fmt.Errorf("local runner command %q failed: %w", args[0], err)
	}

	return stdout.String(), nil
}

func (runtime *MacVMRuntime) runInteractiveRunnerCommand(
	ctx context.Context,
	runnerPath string,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) error {
	cmd := exec.CommandContext(ctx, runnerPath, args...)
	cmd.Dir = runtime.paths.WorkDir
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("local runner command %q failed: %w", args[0], err)
	}

	return nil
}

func (runtime *MacVMRuntime) waitForDaemonExit(ctx context.Context) error {
	pid, err := runtime.readDaemonPID()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		return err
	}
	if !processRunning(pid) {
		return nil
	}

	waitCtx, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	ticker := time.NewTicker(stopPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-waitCtx.Done():
			return fmt.Errorf(
				"local runner daemon did not exit within %s after stop signal",
				stopTimeout,
			)
		case <-ticker.C:
			if !processRunning(pid) {
				return nil
			}
		}
	}
}

func (runtime *MacVMRuntime) readDaemonPID() (int, error) {
	pidPath := filepath.Join(runtime.paths.WorkDir, vmPIDFileName)
	pidData, err := os.ReadFile(pidPath)
	if err != nil {
		return 0, err
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
	if err != nil {
		return 0, fmt.Errorf("failed to parse local runner daemon PID from %s: %w", pidPath, err)
	}
	if pid <= 0 {
		return 0, fmt.Errorf("local runner daemon PID must be greater than zero: %d", pid)
	}

	return pid, nil
}

func processRunning(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}

	err = process.Signal(syscall.Signal(0))

	return err == nil || errors.Is(err, syscall.EPERM)
}

func readRunnerState(statePath string) (*runnerState, error) {
	stateFile, err := os.Open(statePath) //nolint:gosec // deployment-owned state path
	if err != nil {
		return nil, fmt.Errorf("failed to open local VM state file %s: %w", statePath, err)
	}
	defer func() { _ = stateFile.Close() }()

	var state runnerState
	if err := json.NewDecoder(stateFile).Decode(&state); err != nil {
		return nil, fmt.Errorf("failed to parse local VM state file %s: %w", statePath, err)
	}
	if _, err := runtimeEndpointFromRunnerState(&state); err != nil {
		return nil, err
	}

	return &state, nil
}

func validatePort(name string, port int) error {
	if port <= 0 || port > maxTCPPort {
		return fmt.Errorf("local VM state contains invalid %s port: %d", name, port)
	}

	return nil
}

const sidecarForwardPrefix = "sidecar."

// A deployment whose VM has never started publishes nothing yet.
func (runtime *MacVMRuntime) readSidecarForwards() (map[string]runnerForwardState, error) {
	state, err := readRunnerState(runtime.paths.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]runnerForwardState{}, nil
	}
	if err != nil {
		return nil, err
	}

	return state.Forwards, nil
}

// macForwards publishes guest endpoints on the host through the runner's
// forward porcelain, which applies mappings while the VM keeps running.
type macForwards struct {
	read   func() (map[string]runnerForwardState, error)
	update func(ctx context.Context, args ...string) error
}

func (forwards macForwards) opened() ([]sidecar.PublishedPort, error) {
	current, err := forwards.read()
	if err != nil {
		return nil, err
	}
	ports := []sidecar.PublishedPort{}
	for _, name := range slices.Sorted(maps.Keys(current)) {
		service, index, owned := parseForwardName(name)
		if !owned {
			continue
		}
		forward := current[name]
		ports = append(ports, sidecar.PublishedPort{
			Sidecar: service, Index: index, HostIP: forward.HostIP,
			HostPort: forward.HostPort, RuntimePort: forward.GuestPort,
		})
	}

	return ports, nil
}

func (forwards macForwards) open(ctx context.Context, ports []sidecar.PublishedPort) error {
	current, err := forwards.read()
	if err != nil {
		return err
	}
	wanted := make(map[string]runnerForwardState, len(ports))
	published := make(map[string]sidecar.PublishedPort, len(ports))
	for _, port := range ports {
		// A guest port appears once the container serves the endpoint, so an
		// unbound declaration withdraws its forward and keeps enablement.
		if port.RuntimePort == 0 {
			continue
		}
		published[forwardName(port)] = port
		wanted[forwardName(port)] = runnerForwardState{
			HostIP: port.HostIP, HostPort: port.HostPort, GuestPort: port.RuntimePort,
		}
	}
	// Forward ownership survives a removed container, so interrupted cleanup is retryable.
	for _, name := range slices.Sorted(maps.Keys(current)) {
		if _, _, owned := parseForwardName(name); !owned || current[name] == wanted[name] {
			continue
		}
		if err := forwards.update(ctx, "remove", name); err != nil {
			return err
		}
	}
	// One unavailable host port must not withhold the other sidecars' forwards.
	var failures []error
	for _, name := range slices.Sorted(maps.Keys(wanted)) {
		port := wanted[name]
		if current[name] == port {
			continue
		}
		if err := forwards.update(ctx, "add", "--host-ip", port.HostIP,
			fmt.Sprintf("%s:%d:%d", name, port.GuestPort, port.HostPort)); err != nil {
			source := published[name]
			failures = append(failures, sidecar.ClassifyPortConflict(
				source.Sidecar,
				[]sidecar.Port{{Name: source.Name, HostPort: source.HostPort}},
				err, err.Error(),
			))
		}
	}

	return errors.Join(failures...)
}

func forwardName(port sidecar.PublishedPort) string {
	return sidecarForwardPrefix + port.Sidecar + "." + strconv.Itoa(port.Index)
}

func parseForwardName(name string) (string, int, bool) {
	trimmed, found := strings.CutPrefix(name, sidecarForwardPrefix)
	if !found {
		return "", 0, false
	}
	service, suffix, found := strings.Cut(trimmed, ".")
	if !found || service == "" {
		return "", 0, false
	}
	index, err := strconv.Atoi(suffix)
	if err != nil {
		return "", 0, false
	}

	return service, index, true
}
