// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/nodeaccess"
	starlarkjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
)

type deploymentModule struct {
	dir  config.DeploymentDir
	mask *secretMask
}

func (d *deploymentModule) value() starlark.Value {
	return module("deployment", starlark.StringDict{
		"set_node":    starlark.NewBuiltin("deployment.set_node", d.setNode),
		"nodes":       starlark.NewBuiltin("deployment.nodes", d.nodes),
		"node":        starlark.NewBuiltin("deployment.node", d.node),
		"set_command": starlark.NewBuiltin("deployment.set_command", d.setCommand),
		"set_secrets": starlark.NewBuiltin("deployment.set_secrets", d.setSecrets),
		"secrets":     starlark.NewBuiltin("deployment.secrets", d.secrets),
	})
}

// setNode merges the given details into a node, using the field names of
// deployment.json, and writes the file right away so later presets and
// commands see the node.
func (d *deploymentModule) setNode(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var name string
	if err := starlark.UnpackPositionalArgs(builtin.Name(), args, nil, 1, &name); err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("%s: node name must not be empty", builtin.Name())
	}

	info, err := readDeploymentInfo(d.dir)
	if err != nil {
		return nil, err
	}
	node := info.Nodes[name]
	if err := decodeKwargs(thread, kwargs, &node); err != nil {
		return nil, fmt.Errorf("%s: node %q: %w", builtin.Name(), name, err)
	}
	if err := validateNode(node); err != nil {
		return nil, fmt.Errorf("%s: node %q: %w", builtin.Name(), name, err)
	}

	if info.Nodes == nil {
		info.Nodes = map[string]config.DeploymentNode{}
	}
	info.Nodes[name] = node
	// The connection is derived from the nodes, so it must be derived again.
	info.Connection = nil

	return starlark.None, config.WriteDeploymentInfo(d.dir.Root(), info)
}

func validateNode(node config.DeploymentNode) error {
	for field, port := range map[string]string{
		"database.dbPort": node.Database.DbPort,
		"database.uiPort": node.Database.UiPort,
	} {
		if port == "" {
			continue
		}
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return fmt.Errorf("%s %q is not a port number", field, port)
		}
		if node.PublicIp == "" && node.PrivateIp == "" && node.DnsName == "" {
			return fmt.Errorf("%s needs a host: set publicIp, privateIp or dnsName", field)
		}
	}
	if node.Access != nil {
		if err := nodeaccess.Validate(node.Access); err != nil {
			return fmt.Errorf("access: %w", err)
		}
	}

	return nil
}

// setCommand publishes a command that runs on a node through the node's
// access, such as the command behind `exasol shell container`.
func (d *deploymentModule) setCommand(
	_ *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var (
		name, node string
		argv       *starlark.List
		tty        bool
	)
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
		"name", &name, "node", &node, "argv", &argv, "tty?", &tty,
	); err != nil {
		return nil, err
	}
	command, err := commandArgv(argv, false, "")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", builtin.Name(), err)
	}

	info, err := readDeploymentInfo(d.dir)
	if err != nil {
		return nil, err
	}
	if _, ok := info.Nodes[node]; !ok {
		return nil, fmt.Errorf("%s: the deployment has no node %q", builtin.Name(), node)
	}
	if info.Commands == nil {
		info.Commands = map[string]config.NodeCommand{}
	}
	info.Commands[name] = config.NodeCommand{Node: node, Argv: command, Tty: tty}

	return starlark.None, config.WriteDeploymentInfo(d.dir.Root(), info)
}

func (d *deploymentModule) nodes(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs); err != nil {
		return nil, err
	}
	info, err := readDeploymentInfo(d.dir)
	if err != nil {
		return nil, err
	}
	if info.Nodes == nil {
		info.Nodes = map[string]config.DeploymentNode{}
	}

	return toStarlark(thread, info.Nodes)
}

func (d *deploymentModule) node(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var name string
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs, "name", &name); err != nil {
		return nil, err
	}
	info, err := readDeploymentInfo(d.dir)
	if err != nil {
		return nil, err
	}
	node, ok := info.Nodes[name]
	if !ok {
		return nil, fmt.Errorf("%s: the deployment has no node %q", builtin.Name(), name)
	}

	return toStarlark(thread, node)
}

func readDeploymentInfo(dir config.DeploymentDir) (*config.DeploymentInfo, error) {
	info := &config.DeploymentInfo{}
	if err := readJSON(dir.NodeDetailsPath(), info); err != nil {
		return nil, err
	}

	return info, nil
}

// setSecrets merges the given values into secrets.json, using its field
// names.
func (d *deploymentModule) setSecrets(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if err := starlark.UnpackPositionalArgs(builtin.Name(), args, nil, 0); err != nil {
		return nil, err
	}
	secrets := &config.Secrets{}
	if err := readJSON(d.dir.SecretsPath(), secrets); err != nil {
		return nil, err
	}
	if err := decodeKwargs(thread, kwargs, secrets); err != nil {
		return nil, fmt.Errorf("%s: %w", builtin.Name(), err)
	}
	if err := d.maskSecrets(secrets); err != nil {
		return nil, err
	}

	return starlark.None, config.WriteSecrets(d.dir.Root(), secrets)
}

func (d *deploymentModule) secrets(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs); err != nil {
		return nil, err
	}
	secrets := &config.Secrets{}
	if err := readJSON(d.dir.SecretsPath(), secrets); err != nil {
		return nil, err
	}
	if err := d.maskSecrets(secrets); err != nil {
		return nil, err
	}

	return toStarlark(thread, secrets)
}

// maskSecrets masks every password. Other values in secrets.json, such as
// bucket user names, are short common words that masking would garble
// output with.
func (d *deploymentModule) maskSecrets(secrets *config.Secrets) error {
	data, err := json.Marshal(secrets)
	if err != nil {
		return err
	}
	var document any
	if err := json.Unmarshal(data, &document); err != nil {
		return err
	}
	d.maskPasswords(document, "")

	return nil
}

func (d *deploymentModule) maskPasswords(value any, key string) {
	switch typed := value.(type) {
	case map[string]any:
		for childKey, child := range typed {
			d.maskPasswords(child, childKey)
		}
	case string:
		if strings.HasSuffix(strings.ToLower(key), "password") {
			d.mask.add(typed)
		}
	default:
	}
}

// readJSON leaves target unchanged when the file does not exist yet.
func readJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	return json.Unmarshal(data, target)
}

// decodeKwargs merges keyword arguments into target as JSON fields, and
// rejects fields target does not have.
func decodeKwargs(thread *starlark.Thread, kwargs []starlark.Tuple, target any) error {
	fields := starlark.NewDict(len(kwargs))
	for _, kwarg := range kwargs {
		if err := fields.SetKey(kwarg[0], kwarg[1]); err != nil {
			return err
		}
	}
	encoded, err := encodeJSON(thread, fields)
	if err != nil {
		return err
	}

	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.DisallowUnknownFields()

	return decoder.Decode(target)
}

func encodeJSON(thread *starlark.Thread, value starlark.Value) (string, error) {
	encoded, err := starlark.Call(thread, starlarkjson.Module.Members["encode"],
		starlark.Tuple{value}, nil)
	if err != nil {
		return "", err
	}
	text, _ := starlark.AsString(encoded)

	return text, nil
}

func toStarlark(thread *starlark.Thread, value any) (starlark.Value, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}

	return starlark.Call(thread, starlarkjson.Module.Members["decode"],
		starlark.Tuple{starlark.String(data)}, nil)
}
