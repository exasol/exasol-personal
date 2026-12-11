// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/spf13/cobra"
)

func noLockEnv(value string, set bool) func(string) (string, bool) {
	return func(name string) (string, bool) {
		if name == noLockEnvVar && set {
			return value, true
		}

		return "", false
	}
}

// noLockTestRoot builds a command tree with the launcher's flag
// registrations, so noLockSource sees which options take a value.
func noLockTestRoot() *cobra.Command {
	common := &CommonFlags{}
	root := &cobra.Command{Use: "exasol"}
	registerNoLockFlag(root, &RootFlags{})
	registerLogLevelFlag(root, common)
	run := func(*cobra.Command, []string) error { return nil }
	for _, use := range []string{"status", "init"} {
		cmd := &cobra.Command{Use: use, RunE: run}
		registerDeploymentDirFlag(cmd, common)
		registerVerboseFlag(cmd, common)
		root.AddCommand(cmd)
	}
	diag := &cobra.Command{Use: "diag"}
	diag.AddCommand(&cobra.Command{Use: "unlock", RunE: run})
	root.AddCommand(diag)

	return root
}

func TestNoLockSourceFromArguments(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		args []string
		want string
	}{
		"no option": {
			args: []string{"status"},
			want: "",
		},
		"before the subcommand": {
			args: []string{"--no-lock", "status"},
			want: noLockFlag,
		},
		"after the subcommand": {
			args: []string{"diag", "unlock", "--no-lock"},
			want: noLockFlag,
		},
		"with true": {
			args: []string{"status", "--no-lock=true"},
			want: noLockFlag,
		},
		"with false": {
			args: []string{"status", "--no-lock=false"},
			want: "",
		},
		"invalid value": {
			args: []string{"status", "--no-lock=maybe"},
			want: "",
		},
		"last occurrence wins": {
			args: []string{"--no-lock", "status", "--no-lock=0"},
			want: "",
		},
		"after the end of options": {
			args: []string{"status", "--", "--no-lock"},
			want: "",
		},
		"other option containing it": {
			args: []string{"status", "--no-locking"},
			want: "",
		},
		"value containing it": {
			args: []string{"init", "--deployment-dir", "x--no-lock"},
			want: "",
		},
		"single dash": {
			args: []string{"status", "-no-lock"},
			want: "",
		},
		"option name as a deployment id": {
			args: []string{"status", "-d", "no-lock"},
			want: "",
		},
		"option as the deployment name": {
			args: []string{"status", "-d", "--no-lock"},
			want: "",
		},
		"option as the deployment directory": {
			args: []string{"status", "--deployment-dir", "--no-lock"},
			want: "",
		},
		"option as the value of a root option": {
			args: []string{"--log-level", "--no-lock", "status"},
			want: "",
		},
		"after an option with its value": {
			args: []string{"status", "--deployment-dir=x", "--no-lock"},
			want: noLockFlag,
		},
		"after a flag without a value": {
			args: []string{"status", "-v", "--no-lock"},
			want: noLockFlag,
		},
		"after an unknown command": {
			args: []string{"unknown", "--no-lock"},
			want: noLockFlag,
		},
		"with help": {
			args: []string{"status", "--help", "--no-lock"},
			want: noLockFlag,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			env := noLockEnv("", false)

			// When
			got := noLockSource(noLockTestRoot(), testCase.args, env)

			// Then
			if got != testCase.want {
				t.Errorf("noLockSource(%q) = %q, want %q", testCase.args, got, testCase.want)
			}
		})
	}
}

func TestNoLockSourceFromEnvironment(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		value string
		set   bool
		args  []string
		want  string
	}{
		"unset":              {want: ""},
		"one":                {value: "1", set: true, want: noLockEnvVar},
		"true":               {value: "true", set: true, want: noLockEnvVar},
		"true in capitals":   {value: "TRUE", set: true, want: noLockEnvVar},
		"surrounding spaces": {value: " 1 ", set: true, want: noLockEnvVar},
		"empty":              {value: "", set: true, want: ""},
		"zero":               {value: "0", set: true, want: ""},
		"false":              {value: "false", set: true, want: ""},
		"other value":        {value: "yes", set: true, want: ""},
		"option takes precedence": {
			value: "1", set: true, args: []string{"--no-lock"}, want: noLockFlag,
		},
		"explicit false keeps locks": {
			value: "1", set: true, args: []string{"--no-lock=false"}, want: "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			env := noLockEnv(testCase.value, testCase.set)

			// When
			got := noLockSource(noLockTestRoot(), append([]string{"status"}, testCase.args...), env)

			// Then
			if got != testCase.want {
				t.Errorf("noLockSource with %s=%q = %q, want %q",
					noLockEnvVar, testCase.value, got, testCase.want)
			}
		})
	}
}

//nolint:paralleltest // Mutates shared terminal message queues.
func TestSelectLockerKeepsLockingWithoutSource(t *testing.T) {
	// Given
	resetTerminalMessages()
	var stderr bytes.Buffer

	// When
	locker := selectLocker("", &stderr)

	// Then
	if locker == locking.NewDisabledLocker() {
		t.Error("expected the operating system locker")
	}
	if stderr.Len() != 0 {
		t.Errorf("expected no warning, got %q", stderr.String())
	}
}

//nolint:paralleltest // Mutates shared terminal message queues.
func TestSelectLockerDisablesLockingWithOneWarning(t *testing.T) {
	for _, source := range []string{noLockFlag, noLockEnvVar} {
		t.Run(source, func(t *testing.T) { //nolint:paralleltest // See above.
			// Given
			resetTerminalMessages()
			var stderr bytes.Buffer

			// When
			locker := selectLocker(source, &stderr)
			writeTerminalNotices(&stderr)

			// Then
			if locker != locking.NewDisabledLocker() {
				t.Error("expected the disabled locker")
			}
			output := stderr.String()
			if strings.Count(output, "Warning:") != 1 {
				t.Errorf("expected exactly one warning, got %q", output)
			}
			if !strings.Contains(output, source) ||
				!strings.Contains(output, "corrupt the deployment state") {
				t.Errorf("expected the warning to name %s and the risk, got %q", source, output)
			}
		})
	}
}

func TestNoLockFlagReachesNestedSubcommands(t *testing.T) {
	t.Parallel()

	// Given
	state := &RootFlags{}
	root := &cobra.Command{Use: "exasol"}
	child := &cobra.Command{Use: "child"}
	grandchild := &cobra.Command{
		Use:  "grandchild",
		RunE: func(*cobra.Command, []string) error { return nil },
	}
	child.AddCommand(grandchild)
	root.AddCommand(child)
	registerNoLockFlag(root, state)

	// When
	root.SetArgs([]string{"child", "grandchild", "--no-lock"})
	err := root.Execute()
	// Then
	if err != nil {
		t.Fatalf("expected the command to accept --no-lock: %v", err)
	}
	if !state.NoLock {
		t.Error("expected --no-lock to set the root flag state")
	}
}

//nolint:paralleltest // Replaces the default logger.
func TestLogLocksDirSettingReportsTheFolderInUse(t *testing.T) {
	for name, testCase := range map[string]struct {
		value   string
		set     bool
		goos    string
		locker  locking.Locker
		wantLog bool
	}{
		"set": {
			value: "/locks", set: true, locker: locking.NewOSLocker(), wantLog: true,
		},
		"unset": {locker: locking.NewOSLocker()},
		"empty": {value: "", set: true, locker: locking.NewOSLocker()},
		"set while locking is off": {
			value: "/locks", set: true, locker: locking.NewDisabledLocker(),
		},
		"set on Windows": {
			value: "/locks", set: true, goos: "windows", locker: locking.NewOSLocker(),
		},
	} {
		t.Run(name, func(t *testing.T) { //nolint:paralleltest // See above.
			// Given
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			lookupEnv := func(name string) (string, bool) {
				if name == locking.LocksDirEnvVar && testCase.set {
					return testCase.value, true
				}

				return "", false
			}

			// When
			goos := testCase.goos
			if goos == "" {
				goos = "linux"
			}
			logLocksDirSetting(locking.NewContext(t.Context(), testCase.locker), goos, lookupEnv)

			// Then
			logged := strings.Contains(logs.String(), "level=INFO") &&
				strings.Contains(logs.String(), locking.LocksDirEnvVar) &&
				strings.Contains(logs.String(), "path=/locks")
			if logged != testCase.wantLog {
				t.Errorf("logged = %t, want %t; logs: %q", logged, testCase.wantLog, logs.String())
			}
		})
	}
}

func TestEarlyNoLockSourceKeepsLockingWhileAnOptionMayTakeItAsValue(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		args []string
		env  bool
		want string
	}{
		"after an option registered later": {
			args: []string{"init", "--region", "--no-lock"},
			want: "",
		},
		"after a shorthand registered later": {
			args: []string{"init", "-r", "--no-lock"},
			want: "",
		},
		"with the variable set": {
			args: []string{"init", "--region", "--no-lock"}, env: true,
			want: "",
		},
		"after a known flag": {
			args: []string{"init", "-v", "--no-lock"},
			want: noLockFlag,
		},
		"after an option with its value": {
			args: []string{"init", "--region=eu", "--no-lock"},
			want: noLockFlag,
		},
		"after a value": {
			args: []string{"init", "--region", "eu", "--no-lock"},
			want: noLockFlag,
		},
		"as the value of a known option": {
			args: []string{"init", "-d", "--no-lock"},
			want: "",
		},
		"after the end of options": {
			args: []string{"init", "--", "--region", "--no-lock"},
			want: "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given a command whose preset options are not registered yet
			env := noLockEnv("1", testCase.env)

			// When
			got := earlyNoLockSource(noLockTestRoot(), testCase.args, env)

			// Then
			if got != testCase.want {
				t.Errorf("earlyNoLockSource(%q) = %q, want %q", testCase.args, got, testCase.want)
			}
		})
	}
}

//nolint:paralleltest // Mutates shared terminal message queues.
func TestCommandLockerDecidesWithTheOptionsRegisteredLater(t *testing.T) {
	for name, testCase := range map[string]struct {
		register   func(cmd *cobra.Command)
		wantLocker locking.Locker
		wantWarn   bool
	}{
		"an option that takes --no-lock as its value": {
			register: func(cmd *cobra.Command) {
				cmd.Flags().StringP("region", "r", "", "")
			},
			wantLocker: nil,
		},
		"a flag that leaves --no-lock an option": {
			register: func(cmd *cobra.Command) {
				cmd.Flags().BoolP("region", "r", false, "")
			},
			wantLocker: locking.NewDisabledLocker(),
			wantWarn:   true,
		},
	} {
		t.Run(name, func(t *testing.T) { //nolint:paralleltest // See above.
			// Given the startup migration's locker for an ambiguous --no-lock
			resetTerminalMessages()
			root := noLockTestRoot()
			args := []string{"init", "--region", "--no-lock"}
			env := noLockEnv("", false)
			early := earlyNoLockSource(root, args, env)
			migrationLocker := locking.NewOSLocker()
			ctx := locking.NewContext(t.Context(), migrationLocker)
			initCmd, _, err := root.Find(args)
			if err != nil {
				t.Fatalf("find: %v", err)
			}
			testCase.register(initCmd)
			var stderr bytes.Buffer

			// When the preset options are registered
			ctx = commandLocker(ctx, early, noLockSource(root, args, env), "exasol init", &stderr)

			// Then
			want := testCase.wantLocker
			if want == nil {
				want = migrationLocker
			}
			if got := locking.FromContext(ctx); got != want {
				t.Errorf("locker = %v, want %v", got, want)
			}
			if warned := strings.Contains(
				stderr.String(),
				"Warning:",
			); warned != testCase.wantWarn {
				t.Errorf(
					"warned = %t, want %t; stderr: %q",
					warned,
					testCase.wantWarn,
					stderr.String(),
				)
			}
		})
	}
}
