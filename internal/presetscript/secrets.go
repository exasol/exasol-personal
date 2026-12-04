// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"bytes"
	"cmp"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"go.starlark.net/starlark"
)

const maskedSecret = "***"

// secretMask holds the secret values a script has read or set, so script
// output and logs never show them.
type secretMask struct {
	mutex  sync.RWMutex
	values []string
}

func (m *secretMask) add(value string) {
	if value == "" {
		return
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()
	if slices.Contains(m.values, value) {
		return
	}
	m.values = append(m.values, value)
	// A secret that contains another one must be replaced first.
	slices.SortFunc(m.values, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
}

func (m *secretMask) apply(text string) string {
	m.mutex.RLock()
	defer m.mutex.RUnlock()
	for _, value := range m.values {
		text = strings.ReplaceAll(text, value, maskedSecret)
	}

	return text
}

// maskingWriter masks whole lines, so a secret split across two writes is
// still found.
type maskingWriter struct {
	mask    *secretMask
	writer  io.Writer
	pending []byte
}

func (w *maskingWriter) Write(data []byte) (int, error) {
	w.pending = append(w.pending, data...)
	end := bytes.LastIndexByte(w.pending, '\n')
	if end < 0 {
		return len(data), nil
	}
	if _, err := io.WriteString(w.writer, w.mask.apply(string(w.pending[:end+1]))); err != nil {
		return 0, err
	}
	w.pending = append(w.pending[:0], w.pending[end+1:]...)

	return len(data), nil
}

func (w *maskingWriter) flush() error {
	if len(w.pending) == 0 {
		return nil
	}
	_, err := io.WriteString(w.writer, w.mask.apply(string(w.pending)))
	w.pending = nil

	return err
}

// printBuiltin replaces Starlark's print, which writes to standard error
// without masking.
func (m *secretMask) printBuiltin(
	thread *starlark.Thread,
	builtin *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	message, err := joinArgs(builtin.Name(), args, kwargs)
	if err != nil {
		return nil, err
	}
	slog.InfoContext(ContextOf(thread), m.apply(message))

	return starlark.None, nil
}
