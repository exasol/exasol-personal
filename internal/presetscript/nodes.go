// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/nodeaccess"
	"github.com/exasol/exasol-personal/internal/remote"
	"go.starlark.net/starlark"
)

const (
	firstConnectRetry = 500 * time.Millisecond
	maxConnectRetry   = 10 * time.Second
	connectBackoff    = 2
)

// nodeFileShell runs a preset file on a node from standard input, so the
// file needs no upload.
var nodeFileShell = []string{"/bin/bash"}

type nodeRunner struct {
	commands *commandRunner
	dir      config.DeploymentDir
}

func nodeModule(commands *commandRunner, dir config.DeploymentDir) starlark.Value {
	runner := &nodeRunner{commands: commands, dir: dir}

	return module("node", starlark.StringDict{
		"exec": starlark.NewBuiltin("node.exec", runner.exec),
	})
}

type nodeTarget struct {
	name      string
	transport nodeaccess.Transport
	stdoutLog io.Writer
	stderrLog io.Writer
}

// exec runs a command or a preset file on the nodes whose names match a
// name or pattern, and returns each node's result by node name.
func (n *nodeRunner) exec(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var (
		pattern  string
		command  starlark.Value
		file     string
		check    = true
		parallel bool
		logs     *starlark.List
	)
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
		"nodes", &pattern, "command?", &command, "file?", &file, "check?", &check,
		"parallel?", &parallel, "log?", &logs,
	); err != nil {
		return nil, err
	}

	argv, script, err := nodeCommand(PresetOf(thread), command, file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", builtin.Name(), err)
	}
	targets, err := n.targets(builtin.Name(), pattern, logs)
	if err != nil {
		return nil, err
	}

	ctx := ContextOf(thread)
	results := make([]commandResult, len(targets))
	errs := make([]error, len(targets))
	runOne := func(index int) {
		results[index], errs[index] = n.runOn(ctx, targets[index], argv, script)
	}
	if parallel {
		var group sync.WaitGroup
		for index := range targets {
			group.Go(func() { runOne(index) })
		}
		group.Wait()
	} else {
		for index := range targets {
			runOne(index)
		}
	}

	byNode := starlark.NewDict(len(targets))
	for index, target := range targets {
		if err := errs[index]; err != nil && (check || !isExitError(err)) {
			return nil, fmt.Errorf("node %s: %w", target.name, err)
		}
		if err := byNode.SetKey(starlark.String(target.name), results[index].value()); err != nil {
			return nil, err
		}
	}

	return byNode, nil
}

func nodeCommand(preset Preset, command starlark.Value, file string) ([]string, []byte, error) {
	if (command == nil) == (file == "") {
		return nil, nil, errors.New("give either a command or a file")
	}
	if command != nil {
		argv, err := commandArgv(command, false, "")
		return argv, nil, err
	}

	if !filepath.IsLocal(file) {
		return nil, nil, fmt.Errorf("file %q is outside the preset", file)
	}
	script, err := os.ReadFile(filepath.Join(preset.Dir, file))
	if err != nil {
		return nil, nil, err
	}

	// A file checked out on Windows would otherwise fail in the node's shell.
	return nodeFileShell, bytes.ReplaceAll(script, []byte("\r\n"), []byte("\n")), nil
}

func (n *nodeRunner) targets(name, pattern string, logs *starlark.List) ([]nodeTarget, error) {
	info, err := readDeploymentInfo(n.dir)
	if err != nil {
		return nil, err
	}

	var targets []nodeTarget
	for _, nodeName := range slices.Sorted(maps.Keys(info.Nodes)) {
		matched, err := path.Match(pattern, nodeName)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid node pattern %q: %w", name, pattern, err)
		}
		if !matched {
			continue
		}

		transport, err := nodeaccess.Open(n.dir, nodeName, info.Nodes[nodeName])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		prefix := "host(" + nodeName + "): "
		stdoutLog, err := logWriter(name, logs, prefix)
		if err != nil {
			return nil, err
		}
		stderrLog, err := logWriter(name, logs, prefix)
		if err != nil {
			return nil, err
		}
		targets = append(targets, nodeTarget{nodeName, transport, stdoutLog, stderrLog})
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("%s: no node matches %q", name, pattern)
	}

	return targets, nil
}

// runOn retries while the node does not accept connections, since a node
// that was just created takes a while to boot.
func (n *nodeRunner) runOn(
	ctx context.Context, target nodeTarget, argv []string, script []byte,
) (commandResult, error) {
	delay := firstConnectRetry
	for {
		result, err := n.commands.capture(argv[0], target.stdoutLog, target.stderrLog,
			func(stdout, stderr io.Writer) error {
				stdio := nodeaccess.Stdio{Out: stdout, Err: stderr}
				if script != nil {
					stdio.In = bytes.NewReader(script)
				}

				return target.transport.Run(ctx, argv, false, stdio)
			})
		if !errors.Is(err, remote.ErrFailedToConnect) {
			return result, err
		}

		slog.Info("retrying connection to node", "node", target.name, "delay", delay)
		select {
		case <-ctx.Done():
			return result, context.Cause(ctx)
		case <-time.After(delay):
		}
		delay = min(maxConnectRetry, connectBackoff*delay)
	}
}
