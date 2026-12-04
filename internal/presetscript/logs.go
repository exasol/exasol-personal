// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"

	"github.com/exasol/exasol-personal/internal/regexlog"
	"go.starlark.net/starlark"
)

const defaultLogLevel = "info"

var logLevels = map[string]slog.Level{
	defaultLogLevel: slog.LevelInfo,
	"warn":          slog.LevelWarn,
	"error":         slog.LevelError,
}

// logMatch is the value log.match returns, for the `log` argument of
// commands.
type logMatch struct {
	pattern regexlog.Pattern
}

func (m *logMatch) String() string {
	return fmt.Sprintf("log.match(%q)", m.pattern.Regex.String())
}
func (*logMatch) Type() string          { return "log.match" }
func (*logMatch) Freeze()               {}
func (*logMatch) Truth() starlark.Bool  { return starlark.True }
func (*logMatch) Hash() (uint32, error) { return 0, errors.New("unhashable: log.match") }

func logModule(mask *secretMask) starlark.Value {
	return module("log", starlark.StringDict{
		"match": starlark.NewBuiltin("log.match", newLogMatch),
		"info":  starlark.NewBuiltin("log.info", logAt(slog.LevelInfo, mask)),
		"warn":  starlark.NewBuiltin("log.warn", logAt(slog.LevelWarn, mask)),
	})
}

// newLogMatch compiles the pattern right away, so an invalid pattern at
// module level fails when the script loads.
func newLogMatch(
	_ *starlark.Thread, builtin *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var expression, message string
	level := defaultLogLevel
	if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
		"regex", &expression, "message", &message, "level?", &level,
	); err != nil {
		return nil, err
	}

	compiled, err := regexp.Compile(expression)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid pattern %q: %w", builtin.Name(), expression, err)
	}
	slogLevel, ok := logLevels[level]
	if !ok {
		return nil, fmt.Errorf("%s: unknown level %q", builtin.Name(), level)
	}

	return &logMatch{regexlog.Pattern{Regex: compiled, Message: message, Level: slogLevel}}, nil
}

//nolint:contextcheck // The operation context travels with the script thread.
func logAt(level slog.Level, mask *secretMask) func(
	*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple,
) (starlark.Value, error) {
	return func(
		thread *starlark.Thread, builtin *starlark.Builtin,
		args starlark.Tuple, kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		var message string
		if err := starlark.UnpackPositionalArgs(
			builtin.Name(), args, kwargs, 1, &message,
		); err != nil {
			return nil, err
		}
		slog.Log(ContextOf(thread), level, mask.apply(message))

		return starlark.None, nil
	}
}

// logWriter reports the output lines that match the entries of a `log`
// argument.
func logWriter(name string, entries *starlark.List, prefix string) (io.Writer, error) {
	if entries == nil {
		return io.Discard, nil
	}

	patterns := make([]regexlog.Pattern, entries.Len())
	for index := range entries.Len() {
		match, ok := entries.Index(index).(*logMatch)
		if !ok {
			return nil, fmt.Errorf(
				"%s: log entry %d is a %s, want log.match",
				name, index+1, entries.Index(index).Type(),
			)
		}
		patterns[index] = match.pattern
	}

	return regexlog.NewWriter(patterns, prefix), nil
}
