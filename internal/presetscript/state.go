// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"context"

	"go.starlark.net/starlark"
)

const (
	contextKey = "presetscript.context"
	presetKey  = "presetscript.preset"
)

var predeclared = starlark.StringDict{"fail": starlark.NewBuiltin("fail", fail)}

func setThreadState(ctx context.Context, thread *starlark.Thread, preset Preset) {
	thread.SetLocal(contextKey, ctx)
	thread.SetLocal(presetKey, preset)
}

// ContextOf returns the context of the operation a script thread runs in,
// which carries the running preset's resource layer.
func ContextOf(thread *starlark.Thread) context.Context {
	ctx, ok := thread.Local(contextKey).(context.Context)
	if !ok {
		panic("preset script thread without an operation context")
	}

	return ctx
}

// PresetOf returns the preset whose code a script thread runs.
func PresetOf(thread *starlark.Thread) Preset {
	preset, ok := thread.Local(presetKey).(Preset)
	if !ok {
		return Preset{}
	}

	return preset
}

func ownerOf(thread *starlark.Thread) string {
	return PresetOf(thread).Name
}
