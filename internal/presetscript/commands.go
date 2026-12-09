// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	"github.com/exasol/exasol-personal/internal/remote"
	"github.com/exasol/exasol-personal/internal/util"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

const failureOutputLines = 20

type commandRunner struct {
	output io.Writer
	mask   *secretMask
}

type commandResult struct {
	code   int
	stdout string
	stderr string
}

func (r commandResult) value() starlark.Value {
	return starlarkstruct.FromStringDict(starlarkstruct.Default, starlark.StringDict{
		"code":   starlark.MakeInt(r.code),
		"stdout": starlark.String(r.stdout),
		"stderr": starlark.String(r.stderr),
	})
}

// run executes a local command. Commands are argument lists, so arguments
// reach the command unchanged on every host; a string runs only through the
// host's shell.
func (c *commandRunner) run(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var (
		command starlark.Value
		shell   bool
		env     *starlark.Dict
		check   = true
		cwd     string
		logs    *starlark.List
	)
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
		"command", &command, "shell?", &shell, "env?", &env, "check?", &check, "cwd?", &cwd,
		"log?", &logs,
	); err != nil {
		return nil, err
	}

	argv, err := commandArgv(command, shell, runtime.GOOS)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", builtin.Name(), err)
	}
	environment, err := commandEnv(env)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", builtin.Name(), err)
	}
	if cwd == "" {
		cwd = PresetOf(thread).Dir
	}
	stdoutLog, err := logWriter(builtin.Name(), logs, "")
	if err != nil {
		return nil, err
	}
	stderrLog, err := logWriter(builtin.Name(), logs, "")
	if err != nil {
		return nil, err
	}

	result, err := c.capture(argv[0], stdoutLog, stderrLog, func(stdout, stderr io.Writer) error {
		cmd := exec.CommandContext(ContextOf(thread), argv[0], argv[1:]...)
		cmd.Dir = cwd
		cmd.Env = environment
		cmd.Stdout, cmd.Stderr = stdout, stderr

		return util.RunInterruptible(cmd)
	})
	if err != nil && (check || !isExitError(err)) {
		return nil, err
	}

	return result.value(), nil
}

// capture runs a command with separate writers per stream, since the streams
// are copied concurrently. The script gets the output unmasked, while what is
// shown and logged is masked.
func (c *commandRunner) capture(
	name string, stdoutLog, stderrLog io.Writer, run func(stdout, stderr io.Writer) error,
) (commandResult, error) {
	var stdout, stderr bytes.Buffer
	stdoutShown := &maskingWriter{mask: c.mask, writer: io.MultiWriter(c.output, stdoutLog)}
	stderrShown := &maskingWriter{mask: c.mask, writer: io.MultiWriter(c.output, stderrLog)}

	runErr := run(io.MultiWriter(&stdout, stdoutShown), io.MultiWriter(&stderr, stderrShown))
	err := errors.Join(runErr, stdoutShown.flush(), stderrShown.flush())
	result := commandResult{
		code:   exitCode(runErr),
		stdout: stdout.String(),
		stderr: stderr.String(),
	}
	if err != nil {
		return result, commandFailure(name, err, c.mask.apply(result.stderr))
	}

	return result, nil
}

func commandArgv(command starlark.Value, shell bool, goos string) ([]string, error) {
	if text, ok := starlark.AsString(command); ok {
		if !shell {
			return nil, errors.New("a command string needs shell = True")
		}
		if goos == "windows" {
			return []string{"cmd", "/c", text}, nil
		}

		return []string{"sh", "-c", text}, nil
	}
	if shell {
		return nil, errors.New("shell = True needs a command string")
	}

	list, ok := command.(*starlark.List)
	if !ok || list.Len() == 0 {
		return nil, fmt.Errorf("command must be a non-empty list, got %s", command.Type())
	}
	argv := make([]string, list.Len())
	for index := range list.Len() {
		arg, ok := starlark.AsString(list.Index(index))
		if !ok {
			return nil, fmt.Errorf("command argument %d is not a string", index+1)
		}
		argv[index] = arg
	}

	return argv, nil
}

// commandEnv adds variables to the launcher's environment, which carries
// provider credentials.
func commandEnv(env *starlark.Dict) ([]string, error) {
	environment := os.Environ()
	if env == nil {
		return environment, nil
	}

	for _, item := range env.Items() {
		name, nameOK := starlark.AsString(item[0])
		value, valueOK := starlark.AsString(item[1])
		if !nameOK || !valueOK {
			return nil, fmt.Errorf("env entry %s must map a string to a string", item[0])
		}
		environment = append(environment, name+"="+value)
	}

	return environment, nil
}

func isExitError(err error) bool {
	_, ok := exitStatus(err)

	return ok
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if code, ok := exitStatus(err); ok {
		return code
	}

	return -1
}

func exitStatus(err error) (int, bool) {
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode(), true
	}
	if exitErr, ok := errors.AsType[*remote.ExitError](err); ok {
		return exitErr.ExitStatus(), true
	}

	return 0, false
}

func commandFailure(name string, err error, stderr string) error {
	lines := strings.Split(strings.TrimRight(stderr, "\r\n"), "\n")
	tail := strings.TrimSpace(strings.Join(lines[max(0, len(lines)-failureOutputLines):], "\n"))
	if tail == "" {
		return fmt.Errorf("command %s failed: %w", name, err)
	}

	return fmt.Errorf("command %s failed: %w\n%s", name, err, tail)
}

type lockedWriter struct {
	mutex  sync.Mutex
	writer io.Writer
}

func (w *lockedWriter) Write(data []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	return w.writer.Write(data)
}
