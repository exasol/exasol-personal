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
	"path/filepath"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localruntime"
)

const testLocalDBPortConfig = "db:28563"

type logCaptureHandler struct {
	records []slog.Record
}

func (*logCaptureHandler) Enabled(context.Context, slog.Level) bool {
	return true
}

func (h *logCaptureHandler) Handle(_ context.Context, record slog.Record) error {
	h.records = append(h.records, record.Clone())

	return nil
}

func (h *logCaptureHandler) WithAttrs([]slog.Attr) slog.Handler {
	return h
}

func (h *logCaptureHandler) WithGroup(string) slog.Handler {
	return h
}

func TestValidateLocalPlatform_AcceptsMacOSAppleSilicon(t *testing.T) {
	t.Parallel()

	// Given / When
	err := validateLocalPlatform(localMacOS, localMacArch)
	// Then
	if err != nil {
		t.Fatalf("expected platform to be accepted, got %v", err)
	}
}

func TestLocalBackendPrepareNormalizesAutomaticPortsOnce(t *testing.T) {
	t.Parallel()

	for _, rawPorts := range []string{"", "auto", "db:0"} {
		t.Run(fmt.Sprintf("ports_%q", rawPorts), func(t *testing.T) {
			t.Parallel()
			deployment := config.NewDeploymentDir(t.TempDir())
			writeTestLocalRecord(t, deployment, fmt.Sprintf(`
local:
  ports: %q
`, rawPorts))
			manifest := &localRecord{
				Local: &localSettings{Ports: rawPorts},
			}
			backend := newLocalBackendForPlatform(
				deployment,
				manifest,
				&endpointRuntimeStub{deployment: deployment},
				localLinuxOS,
				localLinuxAMD64,
			)
			listenCalls := 0
			backend.ports = testLocalPortAllocator(
				t,
				localMinimumAutomaticPort,
				localMaximumPort,
				func(_ string, port int) bool {
					listenCalls++
					return port == localDatabasePort
				},
			)

			if err := backend.Prepare(
				context.Background(), io.Discard, io.Discard, localruntime.PrepareOptions{},
			); err != nil {
				t.Fatalf("first preparation failed: %v", err)
			}
			if err := backend.Prepare(
				context.Background(), io.Discard, io.Discard, localruntime.PrepareOptions{},
			); err != nil {
				t.Fatalf("repeated preparation failed: %v", err)
			}

			persisted, err := readLocalRecord(deployment)
			if err != nil {
				t.Fatalf("read migrated manifest failed: %v", err)
			}
			if persisted.Local == nil || persisted.Local.Ports != "db:8563" ||
				manifest.Local.Ports != "db:8563" {
				t.Fatalf("expected persisted concrete port, got %#v", persisted.Local)
			}
			if listenCalls != 1 {
				t.Fatalf("expected allocation only on first migration, got %d probes", listenCalls)
			}
			runtimeConfig, err := resolveLocalRuntimeConfigForPlatform(
				manifest, 0, localLinuxOS, localLinuxAMD64,
			)
			if err != nil || runtimeConfig.ports != "db:8563" {
				t.Fatalf("expected migrated runtime input, got %#v, %v", runtimeConfig, err)
			}
		})
	}
}

func TestLocalBackendPreparePreservesExplicitPortMapping(t *testing.T) {
	t.Parallel()

	manifest := &localRecord{
		Local: &localSettings{Ports: "db:28563"},
	}
	deployment := config.NewDeploymentDir(t.TempDir())
	backend := newLocalBackendForPlatform(
		deployment,
		manifest,
		&endpointRuntimeStub{deployment: deployment},
		localLinuxOS,
		localLinuxAMD64,
	)
	backend.ports = testLocalPortAllocator(t, 2, 5, func(string, int) bool {
		t.Fatal("explicit mapping must not invoke the allocator")
		return false
	})

	if err := backend.Prepare(
		context.Background(), io.Discard, io.Discard, localruntime.PrepareOptions{},
	); err != nil {
		t.Fatalf("preparation with explicit mapping failed: %v", err)
	}
	if manifest.Local.Ports != "db:28563" {
		t.Fatalf("explicit mapping changed to %q", manifest.Local.Ports)
	}
}

func TestLocalBackendPrepareAllocationFailurePreservesManifest(t *testing.T) {
	t.Parallel()

	deployment := config.NewDeploymentDir(t.TempDir())
	original := `local:
  ports: auto
`
	writeTestLocalRecord(t, deployment, original)
	manifest := &localRecord{
		Local: &localSettings{Ports: "auto"},
	}
	backend := newLocalBackendForPlatform(
		deployment,
		manifest,
		&endpointRuntimeStub{deployment: deployment},
		localLinuxOS,
		localLinuxAMD64,
	)
	backend.ports = testLocalPortAllocator(t, 2, 5, func(string, int) bool { return false })

	err := backend.Prepare(
		context.Background(), io.Discard, io.Discard, localruntime.PrepareOptions{},
	)

	if err == nil || !strings.Contains(err.Error(), `service "db"`) {
		t.Fatalf("expected allocation failure, got %v", err)
	}
	persisted, readErr := os.ReadFile(filepath.Clean(localRecordPath(deployment)))
	if readErr != nil || string(persisted) != original {
		t.Fatalf("manifest changed after failed migration: %q, %v", persisted, readErr)
	}
}

func TestLocalBackendPrepareAddsMissingDatabaseMapping(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	writeTestLocalRecord(t, deployment, `
local:
  ports: metrics:1234
`)
	manifest := &localRecord{
		Local: &localSettings{Ports: "metrics:1234"},
	}
	backend := newLocalBackendForPlatform(
		deployment,
		manifest,
		&endpointRuntimeStub{deployment: deployment},
		localLinuxOS,
		localLinuxAMD64,
	)
	backend.ports = testLocalPortAllocator(
		t,
		localMinimumAutomaticPort,
		localMaximumPort,
		func(_ string, port int) bool { return port == localDatabasePort },
	)

	// When
	err := backend.Prepare(
		context.Background(), io.Discard, io.Discard, localruntime.PrepareOptions{},
	)
	// Then
	if err != nil {
		t.Fatalf("preparation failed: %v", err)
	}
	persisted, err := readLocalRecord(deployment)
	if err != nil {
		t.Fatalf("read normalized manifest failed: %v", err)
	}
	if persisted.Local == nil || persisted.Local.Ports != "db:8563,metrics:1234" {
		t.Fatalf("expected missing database mapping to be added, got %#v", persisted.Local)
	}
}

func TestValidateLocalPlatform_AcceptsLinux(t *testing.T) {
	t.Parallel()

	for _, architecture := range []string{localLinuxAMD64, localLinuxARM64} {
		if err := validateLocalPlatform(localLinuxOS, architecture); err != nil {
			t.Fatalf("expected linux/%s to be accepted, got %v", architecture, err)
		}
	}
}

func TestValidateLocalPlatform_AcceptsWindowsAMD64(t *testing.T) {
	t.Parallel()

	if err := validateLocalPlatform(localWindowsOS, localWindowsAMD64); err != nil {
		t.Fatalf("expected windows/amd64 to be accepted, got %v", err)
	}
}

func TestValidateLocalPlatform_RejectsUnsupportedPlatform(t *testing.T) {
	t.Parallel()

	// Given / When
	err := validateLocalPlatform("freebsd", "amd64")

	// Then
	if !errors.Is(err, errUnsupportedLocalPlatform) {
		t.Fatalf("expected unsupported platform error, got %v", err)
	}
}

func TestResolveLocalRuntimeConfig_UsesDefaults(t *testing.T) {
	t.Parallel()

	// Given / When
	runtimeConfig, err := resolveLocalRuntimeConfigForPlatform(
		&localRecord{}, 0, localMacOS, localMacArch,
	)
	expectedDefaults := defaultLocalRuntimeConfig(0)
	// Then
	if err != nil {
		t.Fatalf("expected default config, got %v", err)
	}
	if runtimeConfig.cpuCount != expectedDefaults.cpuCount ||
		runtimeConfig.memoryMB != expectedDefaults.memoryMB ||
		runtimeConfig.dataSizeGB != expectedDefaults.dataSizeGB {
		t.Fatalf("unexpected default local config: %#v", runtimeConfig)
	}
}

func TestDefaultLocalRuntimeConfig_UsesHalfHostMemoryWhenAvailable(t *testing.T) {
	t.Parallel()

	expectedMemoryMB := 12288
	runtimeConfig := defaultLocalRuntimeConfig(24576)
	if runtimeConfig.memoryMB != expectedMemoryMB {
		t.Fatalf(
			"expected default memory %d MB, got %d",
			expectedMemoryMB,
			runtimeConfig.memoryMB,
		)
	}
}

func TestResolveLocalRuntimeConfig_UsesManifestValues(t *testing.T) {
	t.Parallel()

	// Given
	manifest := &localRecord{
		Local: &localSettings{
			CPUCount:   4,
			MemoryMB:   8192,
			DataSizeGB: 250,
		},
	}

	// When
	runtimeConfig, err := resolveLocalRuntimeConfigForPlatform(
		manifest, 0, localMacOS, localMacArch,
	)
	// Then
	if err != nil {
		t.Fatalf("expected local config, got %v", err)
	}
	if runtimeConfig.cpuCount != 4 || runtimeConfig.memoryMB != 8192 ||
		runtimeConfig.dataSizeGB != 250 {
		t.Fatalf("unexpected local config: %#v", runtimeConfig)
	}
}

func TestResolveLocalRuntimeConfig_ExplicitMemoryOverridesComputedDefault(t *testing.T) {
	t.Parallel()

	// Given
	manifest := &localRecord{
		Local: &localSettings{
			MemoryMB: 8192,
		},
	}

	// When
	runtimeConfig, err := resolveLocalRuntimeConfigForPlatform(
		manifest, 24576, localMacOS, localMacArch,
	)
	// Then
	if err != nil {
		t.Fatalf("expected local config, got %v", err)
	}
	if runtimeConfig.memoryMB != 8192 {
		t.Fatalf("expected explicit memory override to win, got %d", runtimeConfig.memoryMB)
	}
}

func TestResolveLocalRuntimeConfig_RejectsInvalidValues(t *testing.T) {
	t.Parallel()

	// Given
	manifest := &localRecord{
		Local: &localSettings{DataSizeGB: -1},
	}

	// When
	_, err := resolveLocalRuntimeConfigForPlatform(manifest, 0, localMacOS, localMacArch)

	// Then
	if err == nil {
		t.Fatal("expected invalid local config error, got nil")
	}
}

func TestResolveLocalRuntimeConfig_LinuxIgnoresVMSizing(t *testing.T) {
	t.Parallel()

	manifest := &localRecord{Local: &localSettings{
		CPUCount: -1, MemoryMB: -1, DataSizeGB: -1, Ports: testLocalDBPortConfig,
	}}

	runtimeConfig, err := resolveLocalRuntimeConfigForPlatform(
		manifest, 1024, localLinuxOS, localLinuxAMD64,
	)
	if err != nil {
		t.Fatalf("expected Linux to ignore VM sizing, got %v", err)
	}
	if runtimeConfig.cpuCount != 0 || runtimeConfig.memoryMB != 0 ||
		runtimeConfig.dataSizeGB != 0 || runtimeConfig.ports != testLocalDBPortConfig {
		t.Fatalf("unexpected Linux runtime config: %#v", runtimeConfig)
	}
}

func TestValidateLocalRuntimeConfig_RejectsHostMemoryBelowMinimum(t *testing.T) {
	t.Parallel()

	err := validateLocalRuntimeConfig(
		localRuntimeConfig{cpuCount: 2, memoryMB: 4096, dataSizeGB: 100},
		6144,
	)
	if err == nil {
		t.Fatal("expected host memory validation error, got nil")
	}
	if !strings.Contains(err.Error(), "requires at least 8192 MB host memory") {
		t.Fatalf("unexpected host memory error: %v", err)
	}
	if !strings.Contains(err.Error(), "detected 6144 MB") {
		t.Fatalf("unexpected host memory error: %v", err)
	}
}

func TestValidateLocalRuntimeConfig_PrefersHostMemoryError(t *testing.T) {
	t.Parallel()

	err := validateLocalRuntimeConfig(
		localRuntimeConfig{cpuCount: 2, memoryMB: 2048, dataSizeGB: 100},
		6144,
	)
	if err == nil {
		t.Fatal("expected host memory validation error, got nil")
	}
	if !strings.Contains(err.Error(), "requires at least 8192 MB host memory") {
		t.Fatalf("unexpected host memory error: %v", err)
	}
	if strings.Contains(err.Error(), "memory-mb must be at least 4096 MB") {
		t.Fatalf("expected host memory error to take precedence, got %v", err)
	}
}

func TestValidateLocalRuntimeConfig_RejectsMemoryBelowMinimum(t *testing.T) {
	t.Parallel()

	err := validateLocalRuntimeConfig(
		localRuntimeConfig{cpuCount: 2, memoryMB: 4095, dataSizeGB: 100},
		8192,
	)
	if err == nil {
		t.Fatal("expected minimum memory validation error, got nil")
	}
	if !strings.Contains(err.Error(), "local memory-mb must be at least 4096 MB") {
		t.Fatalf("unexpected minimum memory error: %v", err)
	}
}

func TestValidateLocalRuntimeConfig_AcceptsMinimumMemory(t *testing.T) {
	t.Parallel()

	err := validateLocalRuntimeConfig(
		localRuntimeConfig{cpuCount: 2, memoryMB: 4096, dataSizeGB: 100},
		8192,
	)
	if err != nil {
		t.Fatalf("expected minimum memory to be accepted, got %v", err)
	}
}

func TestLocalBackendConfigure_StoresSupportedContainerEngine(t *testing.T) {
	t.Parallel()

	for _, engine := range []string{"auto", "podman", "docker", "Docker"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()

			// Given
			deployment := config.NewDeploymentDir(t.TempDir())
			manifest := &localRecord{Local: &localSettings{}}
			backend := newLocalBackendForPlatform(
				deployment, manifest, nil, localLinuxOS, localLinuxAMD64,
			)

			// When
			err := backend.Configure(
				context.Background(),
				map[string]string{localContainerEngineConfigName: engine},
			)
			// Then
			if err != nil {
				t.Fatalf("expected %q to be accepted, got %v", engine, err)
			}
			if manifest.Local.ContainerEngine != strings.ToLower(engine) {
				t.Fatalf("expected stored engine %q, got %q",
					strings.ToLower(engine), manifest.Local.ContainerEngine)
			}
		})
	}
}

// An empty value is rejected too, so an unset script variable cannot reset the
// engine to auto.
func TestLocalBackendConfigure_RejectsUnsupportedContainerEngine(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"containerd", "", " "} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()

			// Given
			deployment := config.NewDeploymentDir(t.TempDir())
			manifest := &localRecord{Local: &localSettings{}}
			backend := newLocalBackendForPlatform(
				deployment, manifest, nil, localWindowsOS, localWindowsAMD64,
			)

			// When
			err := backend.Configure(
				context.Background(),
				map[string]string{localContainerEngineConfigName: value},
			)

			// Then
			if err == nil ||
				!strings.Contains(err.Error(), "must be one of auto, docker, podman") {
				t.Fatalf("expected an error naming the supported engines, got %v", err)
			}
			if manifest.Local.ContainerEngine != "" {
				t.Fatalf("expected no stored engine, got %q", manifest.Local.ContainerEngine)
			}
		})
	}
}

func TestLocalBackendConfigure_MacOSIgnoresContainerEngine(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	manifest := &localRecord{Local: &localSettings{}}
	backend := newLocalBackendForPlatform(deployment, manifest, nil, localMacOS, localMacArch)

	// When
	err := backend.Configure(
		context.Background(),
		map[string]string{localContainerEngineConfigName: "docker"},
	)
	// Then
	if err != nil {
		t.Fatalf("expected macOS to ignore the container engine, got %v", err)
	}
	if manifest.Local.ContainerEngine != "" {
		t.Fatalf("expected no stored engine on macOS, got %q", manifest.Local.ContainerEngine)
	}
}

func TestLocalBackendConfigure_KeepsTheRecordedContainerEngine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		record  string
		value   string
		wantErr bool
	}{
		{name: "same engine", record: `{"engine":"docker"}`, value: "docker"},
		{name: "auto", record: `{"engine":"docker"}`, value: "auto"},
		{name: "other engine", record: `{"engine":"docker"}`, value: "podman", wantErr: true},
		{name: "pre-record deployment", value: "docker", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			deployment := config.NewDeploymentDir(t.TempDir())
			manifest := &localRecord{Local: &localSettings{}}
			writeContainerEngineRecord(t, deployment, test.record)
			backend := newLocalBackendForPlatform(
				deployment, manifest, nil, localLinuxOS, localLinuxAMD64,
			)

			err := backend.Configure(
				context.Background(),
				map[string]string{localContainerEngineConfigName: test.value},
			)

			if !test.wantErr {
				if err != nil {
					t.Fatalf("expected %q to be accepted, got %v", test.value, err)
				}

				return
			}
			if err == nil || !strings.Contains(err.Error(), "run `exasol destroy` before") {
				t.Fatalf("expected the change to be refused with guidance, got %v", err)
			}
			if manifest.Local.ContainerEngine != "" {
				t.Fatalf("expected the configuration unchanged, got %q",
					manifest.Local.ContainerEngine)
			}
		})
	}
}

func TestLocalBackendConfigure_AcceptsAnyEngineBeforeFirstStart(t *testing.T) {
	t.Parallel()
	deployment := config.NewDeploymentDir(t.TempDir())
	manifest := &localRecord{Local: &localSettings{}}
	backend := newLocalBackendForPlatform(deployment, manifest, nil, localLinuxOS, localLinuxAMD64)

	for _, value := range []string{"docker", "podman", "auto"} {
		err := backend.Configure(
			context.Background(),
			map[string]string{localContainerEngineConfigName: value},
		)
		if err != nil {
			t.Fatalf("expected %q to be accepted before the first start, got %v", value, err)
		}
	}
}

func TestLocalBackendConfigure_WritesSizingValuesToManifest(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	manifest := &localRecord{
		Local: &localSettings{},
	}

	// When
	backend := newLocalBackendForPlatform(
		deployment, manifest, nil, localMacOS, localMacArch,
	)
	err := backend.Configure(
		context.Background(),
		map[string]string{
			localCPUCountConfigName:   "4",
			localMemoryMBConfigName:   "8192",
			localDataSizeGBConfigName: "250",
		},
	)
	// Then
	if err != nil {
		t.Fatalf("expected local configuration to be written, got %v", err)
	}
	written, err := readLocalRecord(deployment)
	if err != nil {
		t.Fatalf("expected local infrastructure manifest to be readable, got %v", err)
	}
	if written.Local == nil {
		t.Fatal("expected local manifest configuration, got nil")
	}
	if written.Local.CPUCount != 4 ||
		written.Local.MemoryMB != 8192 ||
		written.Local.DataSizeGB != 250 {
		t.Fatalf("unexpected local manifest configuration: %#v", written.Local)
	}
}

func TestLocalBackendConfigure_PreservesPresetValuesAndAppliesOverrides(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	manifest := &localRecord{
		Local: &localSettings{
			CPUCount:   4,
			MemoryMB:   8192,
			DataSizeGB: 250,
			Ports:      testLocalDBPortConfig,
		},
	}
	backend := newLocalBackendForPlatform(
		deployment, manifest, nil, localMacOS, localMacArch,
	)

	// When
	err := backend.Configure(
		context.Background(),
		map[string]string{localCPUCountConfigName: "8"},
	)
	// Then
	if err != nil {
		t.Fatalf("expected local configuration to be written, got %v", err)
	}
	written, err := readLocalRecord(deployment)
	if err != nil {
		t.Fatalf("expected local infrastructure manifest to be readable, got %v", err)
	}
	if written.Local == nil {
		t.Fatal("expected local manifest configuration, got nil")
	}
	if written.Local.CPUCount != 8 ||
		written.Local.MemoryMB != 8192 ||
		written.Local.DataSizeGB != 250 ||
		written.Local.Ports != testLocalDBPortConfig {
		t.Fatalf("unexpected local manifest configuration: %#v", written.Local)
	}
}

//nolint:paralleltest // This test temporarily replaces the process-wide default logger.
func TestLocalBackendConfigure_WarnsForLowMemory(t *testing.T) {
	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	manifest := &localRecord{
		Local: &localSettings{},
	}
	logCapture := &logCaptureHandler{}
	originalLogger := slog.Default()
	slog.SetDefault(slog.New(logCapture))
	defer slog.SetDefault(originalLogger)

	// When
	backend := newLocalBackendForPlatform(
		deployment, manifest, nil, localMacOS, localMacArch,
	)
	err := backend.Configure(
		context.Background(),
		map[string]string{localMemoryMBConfigName: "8192"},
	)
	// Then
	if err != nil {
		t.Fatalf("expected local configuration to be written, got %v", err)
	}
	foundMacNotice := false
	for _, record := range logCapture.records {
		if record.Level == slog.LevelWarn && record.Message == localInfraMemoryNoticeText {
			foundMacNotice = true
		}
	}
	if !foundMacNotice {
		t.Fatalf("expected warning log %q, got %#v", localInfraMemoryNoticeText, logCapture.records)
	}

	logCapture.records = nil
	linuxDeployment := config.NewDeploymentDir(t.TempDir())
	linuxBackend := newLocalBackendForPlatform(
		linuxDeployment,
		&localRecord{},
		nil,
		localLinuxOS,
		localLinuxAMD64,
	)
	if err := linuxBackend.Configure(
		context.Background(), nil,
	); err != nil {
		t.Fatalf("expected Linux configuration to succeed, got %v", err)
	}
	for _, record := range logCapture.records {
		if record.Level == slog.LevelWarn && record.Message == localInfraMemoryNoticeText {
			t.Fatalf("Linux configuration emitted Mac VM notice: %#v", logCapture.records)
		}
	}
}

func TestLocalBackendConfigure_RejectsInvalidSizingValues(t *testing.T) {
	t.Parallel()

	// Given
	deployment := config.NewDeploymentDir(t.TempDir())
	manifest := &localRecord{
		Local: &localSettings{},
	}

	// When
	backend := newLocalBackendForPlatform(
		deployment, manifest, nil, localMacOS, localMacArch,
	)
	err := backend.Configure(
		context.Background(),
		map[string]string{localCPUCountConfigName: "0"},
	)

	// Then
	if err == nil {
		t.Fatal("expected invalid local configuration error, got nil")
	}
}

func TestLocalBackendConfigure_RejectsMemoryBelowMinimum(t *testing.T) {
	t.Parallel()

	deployment := config.NewDeploymentDir(t.TempDir())
	manifest := &localRecord{
		Local: &localSettings{},
	}

	backend := newLocalBackendForPlatform(
		deployment, manifest, nil, localMacOS, localMacArch,
	)
	err := backend.Configure(
		context.Background(),
		map[string]string{localMemoryMBConfigName: "4095"},
	)
	if err == nil {
		t.Fatal("expected minimum memory validation error, got nil")
	}
	if !strings.Contains(err.Error(), "local memory-mb must be at least 4096 MB") {
		t.Fatalf("unexpected minimum memory error: %v", err)
	}
}

func TestLocalBackendConfigure_LinuxIgnoresVMSizingOverrides(t *testing.T) {
	t.Parallel()

	deployment := config.NewDeploymentDir(t.TempDir())
	manifest := &localRecord{
		Local: &localSettings{},
	}
	backend := newLocalBackendForPlatform(
		deployment, manifest, nil, localLinuxOS, localLinuxAMD64,
	)

	err := backend.Configure(
		context.Background(),
		map[string]string{
			localCPUCountConfigName: "invalid", localMemoryMBConfigName: "-1",
			localDataSizeGBConfigName: "0", localPortsConfigName: testLocalDBPortConfig,
		},
	)
	if err != nil {
		t.Fatalf("expected Linux to ignore VM sizing overrides, got %v", err)
	}
	if manifest.Local.CPUCount != 0 || manifest.Local.MemoryMB != 0 ||
		manifest.Local.DataSizeGB != 0 || manifest.Local.Ports != testLocalDBPortConfig {
		t.Fatalf("unexpected Linux manifest configuration: %#v", manifest.Local)
	}
}
