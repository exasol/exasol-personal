// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"go.starlark.net/starlark"
)

// scriptError keeps the primitive's error in the chain, so callers can match
// it with errors.As, and leaves the Starlark backtrace to the debug log.
func scriptError(ctx context.Context, preset, function string, err error) error {
	if err == nil {
		return nil
	}

	if evalErr, ok := errors.AsType[*starlark.EvalError](err); ok {
		slog.Debug("preset script failed",
			"preset", preset, "function", function, "backtrace", evalErr.Backtrace())
	}
	if ctx.Err() != nil {
		return fmt.Errorf("preset %s: %w", preset, context.Cause(ctx))
	}

	return fmt.Errorf("preset %s: %s: %w", preset, function, err)
}

func cancelOnDone(ctx context.Context, thread *starlark.Thread) func() bool {
	return context.AfterFunc(ctx, func() { thread.Cancel(context.Cause(ctx).Error()) })
}

// fail replaces the Starlark builtin so the user sees only the script's
// message.
func fail(
	_ *starlark.Thread, builtin *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	message, err := joinArgs(builtin.Name(), args, kwargs)
	if err != nil {
		return nil, err
	}

	return nil, errors.New(message)
}

// joinArgs formats arguments the way Starlark's print does.
func joinArgs(name string, args starlark.Tuple, kwargs []starlark.Tuple) (string, error) {
	sep := " "
	if err := starlark.UnpackArgs(name, nil, kwargs, "sep?", &sep); err != nil {
		return "", err
	}

	parts := make([]string, 0, len(args))
	for _, arg := range args {
		text, ok := starlark.AsString(arg)
		if !ok {
			text = arg.String()
		}
		parts = append(parts, text)
	}

	return strings.Join(parts, sep), nil
}
