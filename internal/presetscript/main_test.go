// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// helperEnv makes the test binary act as a command that scripts run.
const helperEnv = "PRESETSCRIPT_HELPER"

func TestMain(m *testing.M) {
	if mode := os.Getenv(helperEnv); mode != "" {
		os.Exit(runHelper(mode, os.Args[1:]))
	}

	m.Run()
}

func runHelper(mode string, args []string) int {
	switch mode {
	case "args":
		_, _ = os.Stdout.WriteString(strings.Join(args, "\n"))
	case "env":
		_, _ = os.Stdout.WriteString(os.Getenv(args[0]))
	case "lines":
		for _, line := range args {
			_, _ = os.Stdout.WriteString(line + "\r\n")
		}
	case "exit":
		code, _ := strconv.Atoi(args[0])
		_, _ = os.Stderr.WriteString("helper failed")

		return code
	case "sleep":
		time.Sleep(time.Minute)
	default:
		return 2
	}

	return 0
}
