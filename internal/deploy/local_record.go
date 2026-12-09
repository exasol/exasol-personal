// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localruntime"
	"gopkg.in/yaml.v3"
)

const localRecordFilename = "local-runtime.yaml"

// localRecord holds the local runtime settings in effect: values a preset
// passed, completed with what the launcher resolved, such as allocated ports.
type localRecord struct {
	Local *localSettings `yaml:"local,omitempty"`
	// Applied holds the raw settings last passed by the preset, so only a
	// changed value is applied again.
	Applied map[string]string `yaml:"applied,omitempty"`
}

//nolint:tagliatelle // These YAML keys are part of the stored settings.
type localSettings struct {
	CPUCount        int    `yaml:"cpuCount,omitempty"`
	MemoryMB        int    `yaml:"memoryMB,omitempty"`
	DataSizeGB      int    `yaml:"dataSizeGB,omitempty"`
	Ports           string `yaml:"ports,omitempty"`
	ContainerEngine string `yaml:"containerEngine,omitempty"`
}

func localRecordPath(deployment config.DeploymentDir) string {
	return deployment.Resolve(localRecordFilename)
}

func readLocalRecord(deployment config.DeploymentDir) (*localRecord, error) {
	data, err := os.ReadFile(localRecordPath(deployment))
	if errors.Is(err, os.ErrNotExist) {
		return &localRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	var record localRecord
	if err := yaml.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("failed to read local runtime settings: %w", err)
	}

	return &record, nil
}

func newLocalBackendForDeployment(
	ctx context.Context, deployment config.DeploymentDir,
) (*localBackend, error) {
	record, err := readLocalRecord(deployment)
	if err != nil {
		return nil, err
	}
	resolver, err := deploymentResolver(ctx, deployment)
	if err != nil {
		return nil, err
	}
	backend := newLocalBackend(deployment, record, nil)
	backend.newRuntime = func(ctx context.Context) (localruntime.Runtime, error) {
		return newLocalRuntimeForPlatform(
			ctx, deployment, backend.manifest, resolver, runtime.GOOS, runtime.GOARCH,
			localruntime.DetectContainerEngine,
		)
	}

	return backend, nil
}
