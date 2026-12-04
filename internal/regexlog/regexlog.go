// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package regexlog

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Pattern reports a message for each output line its regex matches. The
// message refers to capture groups as $0, $1 and so on.
type Pattern struct {
	Regex   *regexp.Regexp
	Message string
	Level   slog.Level
}

type writer struct {
	patterns   []Pattern
	lineBuffer bytes.Buffer
	prefix     string
}

// NewWriter returns a writer that reports matching lines. prefix is placed
// before every reported message.
func NewWriter(patterns []Pattern, prefix string) io.Writer {
	return &writer{patterns: patterns, prefix: prefix}
}

// Write adds the data to a buffer. When the buffer contains a full line, it runs
// regexes against it and sends log messages if they match. The buffer is then cleared
// for the next line.
func (w *writer) Write(data []byte) (int, error) {
	count := 0 // count tracks how many bytes we have processed

	for {
		startLen := len(data)

		idx := bytes.IndexByte(data, '\n')
		if idx == -1 {
			tmpCount, err := w.lineBuffer.Write(data)
			count += tmpCount

			return count, err
		}

		tmpCount, err := w.lineBuffer.Write(data[:idx+1])
		count += tmpCount

		if err != nil {
			return count, err
		}

		w.logMatchingPatterns()

		w.lineBuffer.Reset()
		data = data[idx+1:]

		if len(data) >= startLen {
			panic("expected remaining bytes to decrease")
		}
	}
}

// logMatchingPatterns runs every pattern against the current line, without
// its line ending, and logs a message for each one that matches.
func (w *writer) logMatchingPatterns() {
	line := bytes.TrimRight(w.lineBuffer.Bytes(), "\r\n")
	for _, pattern := range w.patterns {
		matches := pattern.Regex.FindSubmatch(line)
		if matches == nil {
			continue
		}

		w.logMatch(pattern, matches)
	}
}

func (w *writer) logMatch(pattern Pattern, matches [][]byte) {
	message := pattern.Message
	// Replace higher group numbers first, so $1 does not consume part of $10.
	for index, match := range slices.Backward(matches) {
		message = strings.ReplaceAll(message, "$"+strconv.Itoa(index), string(match))
	}

	slog.Log(context.Background(), pattern.Level, w.prefix+message)
}
