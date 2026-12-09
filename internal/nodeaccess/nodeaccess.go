// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

// Package nodeaccess opens sessions and runs commands on deployment nodes
// through the access that presets publish for each node.
package nodeaccess

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/remote"
	"github.com/exasol/exasol-personal/internal/resource"
)

const (
	KindSSH        = "ssh"
	KindCommand    = "command"
	defaultSSHPort = "22"
)

var (
	ErrNoAccess    = errors.New("has no shell access")
	ErrUnknownKind = errors.New("unknown access kind")
)

// Stdio connects a command on a node to the launcher.
type Stdio struct {
	In       io.Reader
	Out, Err io.Writer
}

// Transport reaches one node.
type Transport interface {
	// Shell opens an interactive session on the launcher's terminal.
	Shell(ctx context.Context) error
	// Run runs argv on the node. tty runs it in an interactive terminal.
	Run(ctx context.Context, argv []string, tty bool, stdio Stdio) error
}

// Validate checks that access has the fields its kind needs.
func Validate(access *config.NodeAccess) error {
	switch access.Kind {
	case KindSSH:
		if access.User == "" || access.KeyFile == "" {
			return errors.New("ssh access needs user and keyFile")
		}
	case KindCommand:
		if (access.Resource == "") == (access.Executable == "") {
			return errors.New("command access needs either resource or executable")
		}
	default:
		return fmt.Errorf("%w %q", ErrUnknownKind, access.Kind)
	}

	return nil
}

// Open returns the transport for a node's published access.
func Open(deployment config.DeploymentDir, name string, node config.DeploymentNode) (
	Transport, error,
) {
	if node.Access == nil {
		return nil, fmt.Errorf("node %q %w", name, ErrNoAccess)
	}
	if err := Validate(node.Access); err != nil {
		return nil, fmt.Errorf("node %q: %w", name, err)
	}

	if node.Access.Kind == KindSSH {
		return &sshTransport{
			host:    firstNonEmpty(node.PublicIp, node.DnsName, node.PrivateIp),
			port:    firstNonEmpty(node.Access.Port, defaultSSHPort),
			user:    node.Access.User,
			keyFile: deployment.Resolve(node.Access.KeyFile),
		}, nil
	}

	return &commandTransport{access: *node.Access}, nil
}

func firstNonEmpty(values ...string) string {
	index := slices.IndexFunc(values, func(value string) bool { return value != "" })
	if index < 0 {
		return ""
	}

	return values[index]
}

type sshTransport struct {
	host, port, user, keyFile string
}

func (t *sshTransport) Shell(ctx context.Context) error {
	client, err := t.remote()
	if err != nil {
		return err
	}

	return client.Shell(ctx, os.Stdout, os.Stderr)
}

func (t *sshTransport) Run(ctx context.Context, argv []string, tty bool, stdio Stdio) error {
	client, err := t.remote()
	if err != nil {
		return err
	}
	if tty {
		return client.RunInteractiveCommand(ctx, remote.ShellCommand(argv), stdio.Out, stdio.Err)
	}

	return client.RunCommand(ctx, argv, stdio.In, stdio.Out, stdio.Err)
}

func (t *sshTransport) remote() (*remote.SSHRemote, error) {
	key, err := os.ReadFile(t.keyFile)
	if err != nil {
		return nil, fmt.Errorf("could not read SSH key file: %w", err)
	}

	return remote.NewSshRemote(&remote.SSHConnectionOptions{
		Host: t.host, Port: t.port, User: t.user, Key: key,
	}), nil
}

// commandTransport runs a local executable that reaches the node, so a
// local process already has the launcher's terminal and needs no setup for
// tty.
type commandTransport struct {
	access config.NodeAccess
}

func (t *commandTransport) Shell(ctx context.Context) error {
	return t.start(ctx, t.access.Shell, Stdio{In: os.Stdin, Out: os.Stdout, Err: os.Stderr})
}

//nolint:revive // tty selects the terminal arguments.
func (t *commandTransport) Run(ctx context.Context, argv []string, tty bool, stdio Stdio) error {
	prefix := t.access.Exec
	if tty && len(t.access.ExecTty) > 0 {
		prefix = t.access.ExecTty
	}

	return t.start(ctx, append(slices.Clone(prefix), argv...), stdio)
}

// executable resolves a resource on every use, so a cleared cache or an
// upgraded resource does not leave a stale path.
func (t *commandTransport) executable(ctx context.Context) (string, error) {
	if t.access.Executable != "" {
		return t.access.Executable, nil
	}
	path, err := resource.FromContext(ctx).Resolve(ctx, t.access.Resource)
	if err != nil {
		return "", fmt.Errorf("resource %q: %w", t.access.Resource, err)
	}

	return path, nil
}

func (t *commandTransport) start(ctx context.Context, args []string, stdio Stdio) error {
	executable, err := t.executable(ctx)
	if err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdio.In, stdio.Out, stdio.Err

	return cmd.Run()
}
