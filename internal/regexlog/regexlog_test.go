// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package regexlog_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/regexlog"
	"github.com/stretchr/testify/require"
)

func writeRegexLogger(t *testing.T, regexLogger io.Writer, data []byte) {
	t.Helper()

	count, err := regexLogger.Write(data)
	require.NoError(t, err)
	require.Equal(t, len(data), count)
}

type patternSpec struct {
	regex   string
	message string
	level   slog.Level
}

type writeExpectation struct {
	data        string
	wantWrapped string
	wantLog     string
}

type regexLoggerTestCase struct {
	name     string
	patterns []patternSpec
	node     string
	writes   []writeExpectation
}

func buildPatterns(patterns []patternSpec) []regexlog.Pattern {
	built := make([]regexlog.Pattern, len(patterns))
	for i, p := range patterns {
		built[i] = regexlog.Pattern{
			Regex:   regexp.MustCompile(p.regex),
			Message: p.message,
			Level:   p.level,
		}
	}

	return built
}

// recordHandler collects the records the default logger handles.
type recordHandler struct{ records []slog.Record }

func (*recordHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordHandler) Handle(_ context.Context, record slog.Record) error {
	h.records = append(h.records, record)

	return nil
}

func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordHandler) WithGroup(string) slog.Handler      { return h }

//nolint:paralleltest // Not parallel due to overriding slog
func TestWriter(t *testing.T) {
	cases := []regexLoggerTestCase{
		{
			name: "waitsForFullLine",
			patterns: []patternSpec{{
				regex:   ".*",
				message: "any line",
			}},
			writes: []writeExpectation{
				{data: "HelloWorld", wantWrapped: "HelloWorld", wantLog: ""},
				{data: "\n", wantWrapped: "HelloWorld\n", wantLog: "any line"},
			},
		},
		{
			name: "multipleLinesInSingleChunk",
			patterns: []patternSpec{{
				regex:   ".*",
				message: "any line",
			}},
			writes: []writeExpectation{
				{
					data:        strings.Repeat("\n", 3),
					wantWrapped: strings.Repeat("\n", 3),
					wantLog:     strings.Repeat("any line", 3),
				},
			},
		},
		{
			name: "carriesRemaindersAcrossWrites",
			patterns: []patternSpec{{
				regex:   "specific_message",
				message: "specific_message",
			}},
			writes: []writeExpectation{
				{
					data:        "specific_message\nspecific_",
					wantWrapped: "specific_message\nspecific_",
					wantLog:     "specific_message",
				},
				{
					data: "message\n",
					// nolint:dupword
					wantWrapped: "specific_message\nspecific_message\n",
					wantLog:     "specific_messagespecific_message",
				},
			},
		},
		{
			name: "expandsCapturedGroups",
			patterns: []patternSpec{{
				regex:   `^STATUS: (\S+) (\S+) - (.+)`,
				message: "Phase: $1, State: $2, Detail: $3",
			}},
			writes: []writeExpectation{
				{
					data:        "STATUS: prepare in_progress - Creating directories\n",
					wantWrapped: "STATUS: prepare in_progress - Creating directories\n",
					wantLog:     "Phase: prepare, State: in_progress, Detail: Creating directories",
				},
			},
		},
		{
			name: "capturesWholeLine",
			patterns: []patternSpec{{
				regex:   "^STATUS:.*",
				message: "$0",
			}},
			writes: []writeExpectation{
				{
					data:        "STATUS: prepare in_progress - Creating directories\n",
					wantWrapped: "STATUS: prepare in_progress - Creating directories\n",
					wantLog:     "STATUS: prepare in_progress - Creating directories",
				},
			},
		},
		{
			name: "stripsCarriageReturn",
			patterns: []patternSpec{{
				regex:   `^STEP: (.+)$`,
				message: "$1",
			}},
			writes: []writeExpectation{
				{
					data:        "STEP: Installing\r\n",
					wantWrapped: "STEP: Installing\r\n",
					wantLog:     "Installing",
				},
			},
		},
		{
			name: "substitutesGroupsAboveNine",
			patterns: []patternSpec{{
				regex:   `(a)(b)(c)(d)(e)(f)(g)(h)(i)(j)`,
				message: "$10$1",
			}},
			writes: []writeExpectation{
				{data: "abcdefghij\n", wantWrapped: "abcdefghij\n", wantLog: "ja"},
			},
		},
		{
			name: "addsNodePrefix",
			node: "n11",
			patterns: []patternSpec{{
				regex:   `.*SERVICE-EVENT: (.+)`,
				message: "$1",
			}},
			writes: []writeExpectation{
				{
					data:        "2025-11-29T00:00:00+0000: SERVICE-EVENT: Starting worker...\n",
					wantWrapped: "2025-11-29T00:00:00+0000: SERVICE-EVENT: Starting worker...\n",
					wantLog:     "host(n11): Starting worker...",
				},
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var wrapped bytes.Buffer
			handler := &recordHandler{}
			original := slog.Default()
			slog.SetDefault(slog.New(handler))
			defer slog.SetDefault(original)

			prefix := ""
			if testCase.node != "" {
				prefix = "host(" + testCase.node + "): "
			}
			writer := io.MultiWriter(
				regexlog.NewWriter(buildPatterns(testCase.patterns), prefix),
				&wrapped,
			)

			for resultIndex, write := range testCase.writes {
				writeRegexLogger(t, writer, []byte(write.data))

				require.Equalf(
					t,
					write.wantWrapped,
					wrapped.String(),
					"wrapped output mismatch after write %d",
					resultIndex,
				)
				var logOutput strings.Builder
				for _, record := range handler.records {
					logOutput.WriteString(record.Message)
				}

				require.Equalf(
					t,
					write.wantLog,
					logOutput.String(),
					"log output mismatch after write %d",
					resultIndex,
				)
			}
		})
	}
}

//nolint:paralleltest // Replaces the process-wide default logger.
func TestWriterLogsAtPatternLevel(t *testing.T) {
	// Given
	handler := &recordHandler{}
	original := slog.Default()
	slog.SetDefault(slog.New(handler))
	defer slog.SetDefault(original)
	writer := regexlog.NewWriter(buildPatterns([]patternSpec{
		{regex: "ERROR: (.+)", message: "$1", level: slog.LevelError},
	}), "")

	// When
	writeRegexLogger(t, writer, []byte("ERROR: disk full\n"))

	// Then
	require.Len(t, handler.records, 1)
	require.Equal(t, slog.LevelError, handler.records[0].Level)
	require.Equal(t, "disk full", handler.records[0].Message)
}
