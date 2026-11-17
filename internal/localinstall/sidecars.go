// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package localinstall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"

	"github.com/exasol/exasol-personal/internal/sidecar"
	"go.yaml.in/yaml/v3"
)

const (
	sidecarOwnerLabel      = "com.exasol.launcher.sidecar-owner"
	SidecarNameLabel       = "com.exasol.launcher.sidecar-name"
	sidecarDefinitionLabel = "com.exasol.launcher.sidecar-definition"
)

// How the container runtime reports a claimed address.
var runtimeNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

type SidecarRuntime struct {
	client      ContainerRuntime
	owner       string
	PublishPort func(sidecar.Port) string
	// Named on both sides of a virtual machine boundary.
	EnvDir RuntimePath
}

type SidecarProvider interface {
	Sidecars(ctx context.Context) (*SidecarRuntime, error)
	SidecarHostRunning(ctx context.Context) (bool, error)
}

func (container ContainerListing) SidecarName() string {
	return container.Labels[SidecarNameLabel]
}

func NewSidecarRuntime(
	client ContainerRuntime, owner string, envDir RuntimePath,
) (*SidecarRuntime, error) {
	if client == nil || !runtimeNamePattern.MatchString(owner) {
		return nil, errors.New(
			"sidecar runtime requires a container runtime and a valid deployment owner",
		)
	}

	return &SidecarRuntime{
		client: client, owner: owner, EnvDir: envDir,
	}, nil
}

func (runtime *SidecarRuntime) ContainerName(sidecarName string) string {
	return runtime.owner + "-sidecar-" + sidecarName
}

func (runtime *SidecarRuntime) Matches(
	container ContainerListing, definition sidecar.Definition, secrets sidecar.Secrets,
) (bool, error) {
	// Reachability depends on the host, so published ports stand in for it.
	if !container.Running() || container.SidecarName() != definition.Container.Name {
		return false, nil
	}
	resolved, files, err := resolveDefinition(definition, secrets)
	if err != nil {
		return false, err
	}
	fingerprint, err := runtime.fingerprint(resolved, definition.Volumes)
	if err != nil {
		return false, err
	}
	if container.Labels[sidecarDefinitionLabel] != fingerprint {
		return false, nil
	}

	return runtime.appliedCurrent(definition.Container.Name, resolved, files)
}

func resolveDefinition(
	definition sidecar.Definition, secrets sidecar.Secrets,
) (sidecar.Resolved, []sidecar.File, error) {
	resolved, err := sidecar.Resolve(definition.Container, secrets)
	if err != nil {
		return sidecar.Resolved{}, nil, err
	}
	files, err := sidecar.ResolveFiles(definition, secrets)
	if err != nil {
		return sidecar.Resolved{}, nil, err
	}

	return resolved.WithFiles(files), files, nil
}

func (runtime *SidecarRuntime) List(ctx context.Context) ([]ContainerListing, error) {
	containers, err := runtime.client.List(
		ctx, nil, ContainerFilter{Label: sidecarOwnerLabel + "=" + runtime.owner},
	)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(containers, func(container ContainerListing) bool {
		return container.Labels[sidecarOwnerLabel] != runtime.owner || container.SidecarName() == ""
	}), nil
}

func (runtime *SidecarRuntime) Ensure(
	ctx context.Context, definition sidecar.Definition, secrets sidecar.Secrets,
) error {
	name := definition.Container.Name
	resolved, files, err := resolveDefinition(definition, secrets)
	if err != nil {
		return err
	}
	fingerprint, err := runtime.fingerprint(resolved, definition.Volumes)
	if err != nil {
		return err
	}
	current, err := runtime.appliedCurrent(name, resolved, files)
	if err != nil {
		return err
	}
	converged, err := runtime.converge(ctx, definition.Container, fingerprint, current)
	if err != nil || converged {
		return err
	}
	// A replacement interrupted before it records its values must not inherit
	// the record of the container it replaced.
	if err := runtime.removeRecord(name); err != nil {
		return err
	}
	mounts, err := runtime.writeVolumes(ctx, name, definition.Container.VolumeMounts, files)
	if err != nil {
		return err
	}
	values := make(map[string]string, len(resolved.Container.Env))
	for _, variable := range resolved.Container.Env {
		values[variable.Name] = *variable.Value
	}
	envPath := RuntimePath{}
	remove := noCleanup
	if len(values) > 0 {
		envPath, remove, err = envFile(runtime.EnvDir, name, values)
		if err != nil {
			return err
		}
	}
	defer remove()
	spec := runtime.createSpec(resolved.Container, fingerprint, envPath.RuntimePath)
	spec.Mounts = mounts
	var diagnostic bytes.Buffer
	if err := runtime.client.Create(ctx, spec, io.Discard, &diagnostic); err != nil {
		if commandErr, ok := errors.AsType[*CommandError](err); ok {
			err = commandErr.Err
		}

		return sidecar.ClassifyPortConflict(
			name,
			definition.Container.Ports,
			sidecar.NewStartupError(
				name,
				resolved.Redact(diagnostic.String()),
				resolved.Redact(err.Error()),
			),
			diagnostic.String()+"\n"+err.Error(),
		)
	}

	return runtime.recordApplied(ctx, name, resolved, files)
}

func (runtime *SidecarRuntime) Exec(
	ctx context.Context, container ContainerListing, command []string,
) error {
	err := runtime.client.Exec(ctx, container.ID, command, io.Discard, io.Discard)
	if exitError, ok := errors.AsType[*exec.ExitError](err); ok {
		return fmt.Errorf("command exited with status %d", exitError.ExitCode())
	}

	return err
}

func (runtime *SidecarRuntime) Remove(ctx context.Context, name string) error {
	containers, err := runtime.List(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, container := range containers {
		if container.SidecarName() == name {
			if err := runtime.removeContainer(ctx, container); err != nil {
				failures = append(failures, err)
			}
		}
	}
	if len(failures) == 0 {
		failures = append(failures, runtime.removeRecord(name), runtime.removeVolumes(name))
	}

	return errors.Join(failures...)
}

func (runtime *SidecarRuntime) converge(
	ctx context.Context, definition sidecar.Container, fingerprint string, appliedCurrent bool,
) (bool, error) {
	containers, err := runtime.List(ctx)
	if err != nil {
		return false, fmt.Errorf("sidecar %s: %w", definition.Name, err)
	}
	for _, container := range containers {
		if container.SidecarName() != definition.Name {
			continue
		}
		if container.Running() && appliedCurrent &&
			container.Labels[sidecarDefinitionLabel] == fingerprint {
			return true, nil
		}
		if err := runtime.removeContainer(ctx, container); err != nil {
			return false, err
		}
	}

	return false, nil
}

//nolint:gochecknoglobals // Lookup tables, not state.
var (
	sidecarPulls = map[string]PullPolicy{
		sidecar.Always:       PullAlways,
		sidecar.IfNotPresent: PullIfNotPresent,
		sidecar.Never:        PullNever,
	}
	sidecarRestarts = map[string]RestartPolicy{
		sidecar.Always:    RestartAlways,
		sidecar.OnFailure: RestartOnFailure,
		sidecar.Never:     RestartNever,
	}
)

func (runtime *SidecarRuntime) createSpec(
	container sidecar.Container,
	fingerprint string,
	envPath string,
) ContainerSpec {
	spec := ContainerSpec{
		Name:  runtime.ContainerName(container.Name),
		Image: container.Image,
		Args:  container.Args,
		Labels: map[string]string{
			sidecarOwnerLabel:      runtime.owner,
			SidecarNameLabel:       container.Name,
			sidecarDefinitionLabel: fingerprint,
		},
		Pull:         sidecarPulls[container.ImagePullPolicy],
		Restart:      sidecarRestarts[container.RestartPolicy],
		Network:      runtime.NetworkName(),
		NetworkAlias: container.Name,
		Entrypoint:   container.Command,
		WorkingDir:   container.WorkingDir,
		EnvFile:      envPath,
	}
	for _, port := range container.Ports {
		if port.HostPort == 0 {
			continue
		}
		mapping := PortMapping{
			HostIP: port.HostIP, HostPort: port.HostPort, ContainerPort: port.ContainerPort,
		}
		if runtime.PublishPort != nil {
			mapping.Mapping = runtime.PublishPort(port)
		}
		spec.Ports = append(spec.Ports, mapping)
	}

	return spec
}

// Probes leave the container itself unchanged, so editing one keeps it running.
// The label is inspectable, so sensitive values stay out of it and the applied
// record decides whether a container is current.
func (*SidecarRuntime) fingerprint(
	resolved sidecar.Resolved, volumes []sidecar.Volume,
) (string, error) {
	identity := resolved.Container.Defaults()
	identity.ReadinessProbe = nil
	identity.Env = slices.Clone(identity.Env)
	for index, variable := range identity.Env {
		if resolved.Sensitive(variable.Name) {
			placeholder := "[sensitive]"
			identity.Env[index].Value = &placeholder
		}
	}
	var subject any = identity
	if len(volumes) > 0 {
		subject = struct {
			Container sidecar.Container `yaml:"container"`
			Volumes   []sidecar.Volume  `yaml:"volumes"`
		}{identity, volumes}
	}
	data, err := yaml.Marshal(subject)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:]), nil
}

func (runtime *SidecarRuntime) removeContainer(
	ctx context.Context,
	container ContainerListing,
) error {
	if container.ID == "" {
		return errors.New("sidecar runtime returned an empty container ID")
	}
	if err := runtime.client.Remove(ctx, container.ID, true, nil, nil); err != nil {
		return fmt.Errorf("sidecar %s: %w", container.SidecarName(), err)
	}

	return nil
}
