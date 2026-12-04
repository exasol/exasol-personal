// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	// helperEnv makes the test binary act as a command that scripts run.
	helperEnv = "PRESETSCRIPT_HELPER"
	// helperArg does the same for node access, which takes no environment:
	// the next argument is the mode.
	helperArg = "presetscript-helper"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(helperEnv); mode != "" {
		os.Exit(runHelper(mode, os.Args[1:]))
	}
	if len(os.Args) > 2 && os.Args[1] == helperArg {
		os.Exit(runHelper(os.Args[2], os.Args[3:]))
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
	case "stdin":
		_, _ = io.Copy(os.Stdout, os.Stdin)
	case "sleep":
		time.Sleep(time.Minute)
	default:
		return 2
	}

	return 0
}
