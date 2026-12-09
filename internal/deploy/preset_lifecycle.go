// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"runtime"
	"slices"
	"strconv"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/localruntime"
	"github.com/exasol/exasol-personal/internal/nodeaccess"
	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/exasol/exasol-personal/internal/presetscript"
	"github.com/exasol/exasol-personal/internal/version_check"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

const containerCommand = "container"

// presetLifecycle runs the lifecycle functions of a deployment's presets in
// their recorded order.
type presetLifecycle struct {
	deployment config.DeploymentDir
	state      *config.ExasolPersonalState
	members    []deploymentMember
	local      *localLifecycle
}

type deploymentMember struct {
	config.DeploymentPreset

	manifest *presets.Manifest
}

// DeployOptions carries the options for a single deploy invocation.
type DeployOptions struct {
	UpdateLockfile bool

	// RuntimePreparation carries the approval and progress policy applied
	// before the deployment records an operation in progress.
	RuntimePreparation localruntime.PrepareOptions
}

// StartOptions carries options for a single start invocation.
type StartOptions struct {
	WaitTimeoutSeconds int
	RuntimePreparation localruntime.PrepareOptions
}

// openPresetLifecycle reads the presets recorded in state, which the
// lifecycle updates when a preset configures the local runtime.
func openPresetLifecycle(
	ctx context.Context,
	deployment config.DeploymentDir,
	state *config.ExasolPersonalState,
) (*presetLifecycle, error) {
	members, err := readDeploymentMembers(deployment, state)
	if err != nil {
		return nil, err
	}
	backend, err := newLocalBackendForDeployment(ctx, deployment)
	if err != nil {
		return nil, err
	}

	return &presetLifecycle{
		deployment: deployment,
		state:      state,
		members:    members,
		local: &localLifecycle{
			backend: backend,
			onConfigure: func(preset string, resolved map[string]string) error {
				state.LocalRuntime = true
				if state.Variables == nil {
					state.Variables = map[string]map[string]string{}
				}
				if state.Variables[preset] == nil {
					state.Variables[preset] = map[string]string{}
				}
				maps.Copy(state.Variables[preset], resolved)

				return config.WriteExasolPersonalState(state, deployment)
			},
		},
	}, nil
}

func openDeploymentLifecycle(
	ctx context.Context,
	deployment config.DeploymentDir,
) (*presetLifecycle, error) {
	state, err := config.ReadExasolPersonalState(deployment)
	if err != nil {
		return nil, err
	}

	return openPresetLifecycle(ctx, deployment, state)
}

func readDeploymentMembers(
	deployment config.DeploymentDir,
	state *config.ExasolPersonalState,
) ([]deploymentMember, error) {
	members := make([]deploymentMember, 0, len(state.Presets))
	for _, preset := range state.Presets {
		manifest, err := presets.ReadManifest(deployment.PresetDir(preset.Name))
		if err != nil {
			return nil, err
		}
		members = append(members, deploymentMember{DeploymentPreset: preset, manifest: manifest})
	}

	return members, nil
}

func (l *presetLifecycle) Init(ctx context.Context, out io.Writer) error {
	return l.call(ctx, out, "init", false, nil)
}

func (l *presetLifecycle) Prepare(
	ctx context.Context, out, outErr io.Writer, options localruntime.PrepareOptions,
) error {
	l.local.out, l.local.outErr, l.local.prepareOptions = out, outErr, options

	return l.call(ctx, out, "prepare", false, nil)
}

// Deploy merges every preset's files before the deploy functions run, so
// reconfigured values reach the nodes.
func (l *presetLifecycle) Deploy(
	ctx context.Context, out, outErr io.Writer, options DeployOptions,
) DeploymentLifecycleResult {
	l.local.out, l.local.outErr = out, outErr
	dirs := make([]string, len(l.members))
	for index, member := range l.members {
		dirs[index] = l.deployment.PresetDir(member.Name)
	}
	if err := presets.MergeFiles(l.deployment.FilesDir(), dirs); err != nil {
		return DeploymentLifecycleResult{Database: err}
	}
	extra := starlark.StringDict{"update_lockfile": starlark.Bool(options.UpdateLockfile)}
	err := l.call(ctx, out, "deploy", false, extra)
	if err == nil {
		err = l.call(ctx, out, "install", false, nil)
	}

	return l.local.result(err)
}

func (l *presetLifecycle) Start(
	ctx context.Context, out, outErr io.Writer, waitTimeoutSeconds int,
) DeploymentLifecycleResult {
	l.local.out, l.local.outErr, l.local.waitTimeoutSeconds = out, outErr, waitTimeoutSeconds

	return l.local.result(l.call(ctx, out, "start", false, nil))
}

func (l *presetLifecycle) Stop(
	ctx context.Context,
	out, outErr io.Writer,
) DeploymentLifecycleResult {
	l.local.out, l.local.outErr = out, outErr

	return l.local.result(l.call(ctx, out, "stop", true, nil))
}

func (l *presetLifecycle) Destroy(
	ctx context.Context, out, outErr io.Writer, options DestroyOptions,
) error {
	l.local.out, l.local.outErr, l.local.destroyOptions = out, outErr, options

	return l.call(ctx, out, "destroy", true, nil)
}

// memberVariables returns the values of a preset's variables for this host:
// the value a user set, or else the declared default.
func memberVariables(manifest *presets.Manifest, values map[string]string) (*starlark.Dict, error) {
	vars := starlark.NewDict(len(manifest.Variables))
	for name, definition := range manifest.Variables {
		if !definition.AppliesTo(runtime.GOOS) {
			continue
		}
		value, err := variableValue(definition, values, name)
		if err != nil {
			return nil, err
		}
		if err := vars.SetKey(starlark.String(name), value); err != nil {
			return nil, err
		}
	}

	return vars, nil
}

func variableValue(
	definition *presets.VariableDef, values map[string]string, name string,
) (starlark.Value, error) {
	value, err := parseVariable(definition, values, name)
	if err != nil {
		return nil, err
	}
	switch typed := value.(type) {
	case bool:
		return starlark.Bool(typed), nil
	case int64:
		return starlark.MakeInt64(typed), nil
	case float64:
		return starlark.Float(typed), nil
	default:
		return starlark.String(fmt.Sprint(typed)), nil
	}
}

// parseVariable returns the value a user set for a variable, or else its
// default, as a bool, int64, float64 or string.
func parseVariable(
	definition *presets.VariableDef, values map[string]string, name string,
) (any, error) {
	raw, set := values[name]
	if !set {
		value, err := definition.DefaultScalar()
		if err != nil {
			return nil, fmt.Errorf("variable %q: %w", name, err)
		}
		raw = fmt.Sprint(value)
	}
	kind, err := definition.EffectiveType()
	if err != nil {
		return nil, fmt.Errorf("variable %q: %w", name, err)
	}

	switch kind {
	case "bool":
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("variable %q: %q is not a boolean", name, raw)
		}

		return parsed, nil
	case "number":
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return parsed, nil
		}
		parsed, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("variable %q: %q is not a number", name, raw)
		}

		return parsed, nil
	default:
		return raw, nil
	}
}

// OpenHostShell opens a shell, or runs command, on a node through its
// published access. Without a node, it uses the first node. The local runtime
// opens its own shells, because they depend on the runtime of the host.
func (l *presetLifecycle) OpenHostShell(ctx context.Context, node string, command []string) error {
	if l.state.LocalRuntime {
		local, err := newLocalRuntime(ctx, l.deployment)
		if err != nil {
			return err
		}

		return local.OpenHostShell(ctx, command, os.Stdin, os.Stdout, os.Stderr)
	}
	info, err := config.ReadDeploymentInfo(l.deployment)
	if err != nil {
		return err
	}
	if node == "" {
		names := slices.Sorted(maps.Keys(info.Nodes))
		if len(names) == 0 {
			return ErrNoNodesFound
		}
		node = names[0]
	}
	details, ok := info.Nodes[node]
	if !ok {
		return fmt.Errorf("unknown node %q", node)
	}
	transport, err := nodeaccess.Open(l.deployment, node, details)
	if err != nil {
		return err
	}
	if len(command) == 0 {
		return transport.Shell(ctx)
	}

	return transport.Run(ctx, command, false, standardStdio())
}

// OpenCOSShell runs the command a preset published as `container`.
func (l *presetLifecycle) OpenCOSShell(ctx context.Context) error {
	if l.state.LocalRuntime {
		local, err := newLocalRuntime(ctx, l.deployment)
		if err != nil {
			return err
		}

		return local.OpenContainerShell(ctx, os.Stdin, os.Stdout, os.Stderr)
	}
	info, err := config.ReadDeploymentInfo(l.deployment)
	if err != nil {
		return err
	}
	command, ok := info.Commands[containerCommand]
	if !ok {
		return fmt.Errorf(
			"this deployment has no container shell: no preset publishes a %q command",
			containerCommand,
		)
	}
	transport, err := nodeaccess.Open(l.deployment, command.Node, info.Nodes[command.Node])
	if err != nil {
		return err
	}

	return transport.Run(ctx, command.Argv, command.Tty, standardStdio())
}

// call runs one lifecycle function for every preset. Teardown runs in reverse
// order so that later presets can still reach what earlier ones created.
//
//nolint:revive // reverse selects teardown order.
func (l *presetLifecycle) call(
	ctx context.Context, out io.Writer, function string, reverse bool, extra starlark.StringDict,
) error {
	ctx, err := deploymentContext(ctx, l.deployment)
	if err != nil {
		return err
	}
	scriptPresets := make([]presetscript.Preset, len(l.members))
	for index, member := range l.members {
		scriptPresets[index] = presetscript.Preset{
			Name:         member.Name,
			Dir:          l.deployment.PresetDir(member.Name),
			Dependencies: member.Dependencies,
		}
	}
	scripts := presetscript.New(scriptPresets, presetscript.Launcher(presetscript.Env{
		Output:     out,
		Deployment: l.deployment,
		Local:      l.local,
	}))

	if err := scripts.LoadScripts(ctx); err != nil {
		return err
	}
	members := slices.Clone(l.members)
	if reverse {
		slices.Reverse(members)
	}
	for _, member := range members {
		value, err := l.scriptContext(member, extra)
		if err != nil {
			return err
		}
		l.local.preset = member.Name
		if err := scripts.Call(ctx, member.Name, function, value); err != nil {
			return err
		}
	}

	return nil
}

func (l *presetLifecycle) scriptContext(
	member deploymentMember, extra starlark.StringDict,
) (starlark.Value, error) {
	vars, err := memberVariables(member.manifest, l.state.Variables[member.Name])
	if err != nil {
		return nil, fmt.Errorf("preset %q: %w", member.Name, err)
	}
	fields := starlark.StringDict{
		"vars": vars,
		"deployment": starlarkstruct.FromStringDict(starlarkstruct.Default, starlark.StringDict{
			"id":                starlark.String(l.state.DeploymentId),
			"cluster_identity":  starlark.String(l.state.ClusterIdentity),
			"created_at":        starlark.String(l.state.CreatedAt.UTC().Format(time.RFC3339)),
			"version_check_url": starlark.String(version_check.GetVersionCheckURL()),
		}),
	}
	maps.Copy(fields, extra)

	return starlarkstruct.FromStringDict(starlarkstruct.Default, fields), nil
}

func standardStdio() nodeaccess.Stdio {
	return nodeaccess.Stdio{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}
}
