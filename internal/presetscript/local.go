// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"
	"errors"

	"go.starlark.net/starlark"
)

var errNoLocalRuntime = errors.New("the local runtime is not available to this deployment")

// Local is the local runtime lifecycle the `local` module wraps. Each
// function returns the database outcome. The implementation records sidecar
// failures, which never abort a script.
type Local interface {
	Prepare(ctx context.Context) error
	Deploy(ctx context.Context) error
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Destroy(ctx context.Context) error
}

//nolint:contextcheck // The operation context travels with the script thread.
func localModule(local Local) starlark.Value {
	operations := map[string]func(Local, context.Context) error{
		"prepare": Local.Prepare,
		"deploy":  Local.Deploy,
		"start":   Local.Start,
		"stop":    Local.Stop,
		"destroy": Local.Destroy,
	}
	members := make(starlark.StringDict, len(operations))
	for name, operation := range operations {
		members[name] = starlark.NewBuiltin("local."+name, func(
			thread *starlark.Thread, builtin *starlark.Builtin,
			args starlark.Tuple, kwargs []starlark.Tuple,
		) (starlark.Value, error) {
			if err := starlark.UnpackArgs(builtin.Name(), args, kwargs); err != nil {
				return nil, err
			}
			if local == nil {
				return nil, errNoLocalRuntime
			}

			return starlark.None, operation(local, ContextOf(thread))
		})
	}

	return module("local", members)
}
