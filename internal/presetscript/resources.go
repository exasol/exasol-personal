// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/exasol/exasol-personal/internal/resource"
	"go.starlark.net/starlark"
)

var errWaitTimeout = errors.New("timed out")

// resolveResource returns the local path of a resource, resolved through the
// running preset's resources and then the launcher's.
func resolveResource(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var name string
	if err := starlark.UnpackPositionalArgs(builtin.Name(), args, kwargs, 1, &name); err != nil {
		return nil, err
	}

	ctx := ContextOf(thread)
	path, err := resource.FromContext(ctx).Resolve(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("resource %q: %w", name, err)
	}

	return starlark.String(path), nil
}

func waitModule() starlark.Value {
	return module("wait", starlark.StringDict{
		"until": starlark.NewBuiltin("wait.until", waitUntil),
	})
}

// waitUntil calls predicate until it returns a true value, and returns that
// value.
func waitUntil(
	thread *starlark.Thread, builtin *starlark.Builtin,
	args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var (
		predicate      starlark.Callable
		every, timeout starlark.Value
	)
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
		"predicate", &predicate, "every", &every, "timeout", &timeout,
	); err != nil {
		return nil, err
	}
	interval, err := duration(every)
	if err != nil {
		return nil, fmt.Errorf("%s: every: %w", builtin.Name(), err)
	}
	limit, err := duration(timeout)
	if err != nil {
		return nil, fmt.Errorf("%s: timeout: %w", builtin.Name(), err)
	}

	ctx := ContextOf(thread)
	deadline := time.Now().Add(limit)
	for {
		result, err := starlark.Call(thread, predicate, nil, nil)
		if err != nil || result.Truth() {
			return result, err
		}
		if time.Now().Add(interval).After(deadline) {
			return nil, fmt.Errorf("%s: %w after %s", builtin.Name(), errWaitTimeout, limit)
		}

		select {
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		case <-time.After(interval):
		}
	}
}

// duration accepts seconds as a number or a Go duration string such as "5s".
func duration(value starlark.Value) (time.Duration, error) {
	switch typed := value.(type) {
	case starlark.Int, starlark.Float:
		seconds, ok := starlark.AsFloat(typed)
		if !ok {
			return 0, fmt.Errorf("invalid number of seconds %s", typed)
		}

		return time.Duration(seconds * float64(time.Second)), nil
	case starlark.String:
		return time.ParseDuration(typed.GoString())
	default:
		return 0, fmt.Errorf("want seconds or a duration string, got %s", value.Type())
	}
}
