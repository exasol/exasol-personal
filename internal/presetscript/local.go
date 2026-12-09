// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"
	"errors"
	"fmt"

	"go.starlark.net/starlark"
)

var errNoLocalRuntime = errors.New("the local runtime is not available to this deployment")

// Local is the local runtime lifecycle the `local` module wraps. Each
// function returns the database outcome. The implementation records sidecar
// failures, which never abort a script. Configure and Prepare receive the
// preset's settings as raw values.
type Local interface {
	Configure(ctx context.Context, settings map[string]string) error
	Prepare(ctx context.Context, settings map[string]string) error
	Deploy(ctx context.Context) error
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Destroy(ctx context.Context) error
}

//nolint:contextcheck // The operation context travels with the script thread.
func localModule(local Local) starlark.Value {
	operations := map[string]func(Local, context.Context) error{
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

	settingsOperations := map[string]func(Local, context.Context, map[string]string) error{
		"configure": Local.Configure,
		"prepare":   Local.Prepare,
	}
	for name, operation := range settingsOperations {
		members[name] = settingsBuiltin("local."+name, local, operation)
	}

	return module("local", members)
}

//nolint:contextcheck // The operation context travels with the script thread.
func settingsBuiltin(
	name string, local Local, operation func(Local, context.Context, map[string]string) error,
) *starlark.Builtin {
	return starlark.NewBuiltin(name, func(
		thread *starlark.Thread, builtin *starlark.Builtin,
		args starlark.Tuple, kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		settings := &starlark.Dict{}
		if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
			"settings?", &settings,
		); err != nil {
			return nil, err
		}
		if local == nil {
			return nil, errNoLocalRuntime
		}
		raw, err := rawSettings(settings)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", builtin.Name(), err)
		}

		return starlark.None, operation(local, ContextOf(thread), raw)
	})
}

func rawSettings(settings *starlark.Dict) (map[string]string, error) {
	raw := make(map[string]string, settings.Len())
	for _, item := range settings.Items() {
		key, ok := starlark.AsString(item[0])
		if !ok {
			return nil, fmt.Errorf("setting name %s is not a string", item[0])
		}
		switch value := item[1].(type) {
		case starlark.String:
			raw[key] = string(value)
		case starlark.Int, starlark.Float, starlark.Bool:
			raw[key] = value.String()
		default:
			return nil, fmt.Errorf("setting %q has unsupported type %s", key, value.Type())
		}
	}

	return raw, nil
}
