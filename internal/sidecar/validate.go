// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package sidecar

import (
	"fmt"
	"net/netip"
	pathpkg "path"
	"regexp"
	"slices"
	"strings"

	"github.com/distribution/reference"
)

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// RFC 3986 scheme grammar. Lowercase only, so a reported URL is normalized.
var urlScheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

// named fills an absent container name from the key or file name, which
// already names the sidecar, and rejects a name that contradicts it.
func (definition Definition) named(name, prefix string) (Definition, error) {
	if definition.Container.Name == "" {
		definition.Container.Name = name
	}
	if definition.Container.Name != name {
		return Definition{}, fmt.Errorf("%scontainer.name: must match %q", prefix, name)
	}

	return definition, nil
}

func validName(name string) bool {
	return len(name) <= 63 && dnsLabel.MatchString(name) && name != DatabaseAlias
}

// A saved file holds one definition, so its fields need no prefix; a catalog
// prefixes them with the entry.
func (definition Definition) validate(prefix string) error {
	if err := definition.Container.Validate(prefix + "container"); err != nil {
		return err
	}
	if err := validateVolumes(
		definition.Volumes, definition.Container.VolumeMounts, prefix,
	); err != nil {
		return err
	}

	return validateEndpoints(
		definition.Endpoints, definition.Container.Ports, prefix+"endpoints",
	)
}

func (container Container) Validate(path string) error {
	if !validName(container.Name) {
		return fmt.Errorf("%s.name: expected a DNS label other than database", path)
	}
	if _, err := reference.ParseNormalizedNamed(container.Image); err != nil {
		return fmt.Errorf("%s.image: invalid container image reference", path)
	}
	if !slices.Contains([]string{"", Always, IfNotPresent, Never}, container.ImagePullPolicy) {
		return fmt.Errorf("%s.imagePullPolicy: expected Always, IfNotPresent, or Never", path)
	}
	if !slices.Contains([]string{"", Always, OnFailure, Never}, container.RestartPolicy) {
		return fmt.Errorf("%s.restartPolicy: expected Always, OnFailure, or Never", path)
	}
	if strings.ContainsRune(container.WorkingDir, '\x00') {
		return fmt.Errorf("%s.workingDir: contains a NUL character", path)
	}
	if err := validateEntrypoint(container, path); err != nil {
		return err
	}
	if err := validateEnv(container.Env, path+".env"); err != nil {
		return err
	}

	if err := validatePorts(container.Ports, path); err != nil {
		return err
	}
	if err := validateVolumeMounts(container.VolumeMounts, path+".volumeMounts"); err != nil {
		return err
	}

	return container.ReadinessProbe.validate(container.Ports, path+".readinessProbe")
}

func validateEntrypoint(container Container, path string) error {
	for _, field := range []struct {
		name   string
		values []string
	}{{"command", container.Command}, {"args", container.Args}} {
		for index, value := range field.values {
			if strings.ContainsRune(value, '\x00') {
				return fmt.Errorf("%s.%s[%d]: contains a NUL character", path, field.name, index)
			}
		}
	}

	return nil
}

func validateEnv(environment []EnvVar, path string) error {
	names := make(map[string]bool)
	for index, env := range environment {
		location := fmt.Sprintf("%s[%d]", path, index)
		if env.Name == "" || strings.ContainsAny(env.Name, "=\x00") || names[env.Name] {
			return fmt.Errorf(
				"%s.name: expected a unique environment name without '=' or NUL",
				location,
			)
		}
		names[env.Name] = true
		if env.Value != nil && strings.ContainsRune(*env.Value, '\x00') {
			return fmt.Errorf("%s.value: contains a NUL character", location)
		}
		if env.ValueFrom == nil {
			continue
		}
		if env.Value != nil {
			return fmt.Errorf("%s: value and valueFrom are mutually exclusive", location)
		}
		ref := env.ValueFrom.SecretKeyRef
		if ref == nil || ref.Name == "" || ref.Key == "" {
			return fmt.Errorf("%s.valueFrom.secretKeyRef: name and key are required", location)
		}
	}

	return nil
}

func validatePorts(ports []Port, path string) error {
	names := make(map[string]bool)
	for index, port := range ports {
		location := fmt.Sprintf("%s.ports[%d]", path, index)
		if port.Name != "" {
			if len(port.Name) > 15 || !dnsLabel.MatchString(port.Name) || names[port.Name] {
				return fmt.Errorf(
					"%s.name: expected a unique port DNS label of at most 15 characters",
					location,
				)
			}
			names[port.Name] = true
		}
		if err := port.Validate(location); err != nil {
			return err
		}
	}

	return nil
}

// A declaration for an unpublished port reports nothing, so removing a
// hostPort leaves the document valid.
func validateEndpoints(endpoints []Endpoint, ports []Port, path string) error {
	declared := make(map[string]bool)
	for index, endpoint := range endpoints {
		location := fmt.Sprintf("%s[%d]", path, index)
		named := slices.ContainsFunc(ports, func(port Port) bool {
			return port.Name != "" && port.Name == endpoint.Port
		})
		if !named {
			return fmt.Errorf("%s.port: expected the name of a container port", location)
		}
		if declared[endpoint.Port] {
			return fmt.Errorf("%s.port: expected a unique container port name", location)
		}
		declared[endpoint.Port] = true
		if !urlScheme.MatchString(endpoint.Scheme) {
			return fmt.Errorf("%s.scheme: expected an application protocol such as http", location)
		}
		if endpoint.Path != "" && !strings.HasPrefix(endpoint.Path, "/") {
			return fmt.Errorf("%s.path: expected a path beginning with /", location)
		}
	}

	return nil
}

func (port Port) Validate(path string) error {
	if port.ContainerPort < 1 || port.ContainerPort > 65535 {
		return fmt.Errorf("%s.containerPort: expected 1 through 65535", path)
	}
	if port.HostPort < 0 || port.HostPort > 65535 {
		return fmt.Errorf("%s.hostPort: expected 0 through 65535", path)
	}
	if port.Protocol != "" && port.Protocol != "TCP" {
		return fmt.Errorf("%s.protocol: only TCP is supported", path)
	}
	if port.HostIP != "" {
		address, err := netip.ParseAddr(port.HostIP)
		if err != nil || !address.IsLoopback() {
			return fmt.Errorf("%s.hostIP: local sidecars support only loopback publication", path)
		}
	}

	return nil
}

func validateVolumes(volumes []Volume, mounts []VolumeMount, prefix string) error {
	names := make(map[string]bool)
	for index, volume := range volumes {
		location := fmt.Sprintf("%svolumes[%d]", prefix, index)
		if len(volume.Name) > 63 || !dnsLabel.MatchString(volume.Name) || names[volume.Name] {
			return fmt.Errorf("%s.name: expected a unique DNS label", location)
		}
		names[volume.Name] = true
		if volume.Secret == nil || volume.Secret.SecretName == "" {
			return fmt.Errorf("%s.secret.secretName: a secret source is required", location)
		}
		if err := validateSecretItems(volume.Secret.Items, location+".secret.items"); err != nil {
			return err
		}
	}
	for index, mount := range mounts {
		if !names[mount.Name] {
			return fmt.Errorf(
				"%scontainer.volumeMounts[%d].name: names no volume of this sidecar",
				prefix, index,
			)
		}
	}

	return nil
}

func validateSecretItems(items []KeyToPath, path string) error {
	var paths []string
	for index, projection := range items {
		location := fmt.Sprintf("%s[%d]", path, index)
		if projection.Key == "" {
			return fmt.Errorf("%s.key: is required", location)
		}
		if !relativeFilePath(projection.Path) {
			return fmt.Errorf(
				"%s.path: expected a relative path of '/'-separated names other than "+
					"'.' and '..'",
				location,
			)
		}
		if slices.ContainsFunc(paths, func(other string) bool {
			return pathsClash(projection.Path, other)
		}) {
			return fmt.Errorf(
				"%s.path: is, or lies in a directory that is, another item's path",
				location,
			)
		}
		paths = append(paths, projection.Path)
	}

	return nil
}

func validateVolumeMounts(mounts []VolumeMount, path string) error {
	targets := make(map[string]bool)
	for index, mount := range mounts {
		location := fmt.Sprintf("%s[%d]", path, index)
		target := mount.MountPath
		// The engines separate a bind mount's fields with : and its options with ,.
		if !strings.HasPrefix(target, "/") || target == "/" ||
			pathpkg.Clean(target) != target || targets[target] ||
			strings.ContainsAny(target, ":,") {
			return fmt.Errorf(
				"%s.mountPath: expected a unique absolute path other than /, without : or ,",
				location,
			)
		}
		targets[target] = true
	}

	return nil
}

// A backslash is rejected because Windows hosts read it as a separator, so it
// could carry a '..' segment past the check.
func relativeFilePath(path string) bool {
	if path == "" || path == "." || strings.HasPrefix(path, "/") ||
		strings.ContainsAny(path, "\\\x00") {
		return false
	}

	return !slices.Contains(strings.Split(path, "/"), "..") && pathpkg.Clean(path) == path
}

// pathsClash reports item paths that would need the same name as a file and
// as a directory.
func pathsClash(path, other string) bool {
	return path == other || strings.HasPrefix(path, other+"/") ||
		strings.HasPrefix(other, path+"/")
}
