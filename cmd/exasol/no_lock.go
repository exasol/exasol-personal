// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"io"
	"log/slog"
	"strings"

	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	noLockFlagName = "no-lock"
	noLockFlag     = "--" + noLockFlagName
	noLockEnvVar   = "EXASOL_LAUNCHER_NO_LOCK"
)

func registerNoLockFlag(root *cobra.Command, state *RootFlags) {
	root.PersistentFlags().BoolVar(
		&state.NoLock,
		noLockFlagName,
		false,
		"Run without launcher locks, so other launcher commands can change the "+
			"deployment at the same time and corrupt its state. Setting "+
			noLockEnvVar+" to 1 or true has the same effect",
	)
}

// noLockSource returns the option or variable that disables locking, or an
// empty string. Startup migration locks before Cobra parses the arguments, so
// the option is read from the raw arguments with the flags of the command they
// select, which keeps an option value such as `-d --no-lock` from counting as
// the option. An explicit --no-lock=false keeps locking even when the variable
// is set, and arguments that do not parse, which Cobra rejects later, also
// keep it.
func noLockSource(
	root *cobra.Command, args []string, lookupEnv func(string) (string, bool),
) string {
	flags, noLock := noLockFlagSet(root, args)
	if err := flags.Parse(args); err != nil {
		return ""
	}
	if flags.Changed(noLockFlagName) {
		if *noLock {
			return noLockFlag
		}

		return ""
	}
	if value, ok := lookupEnv(noLockEnvVar); ok && envDisablesLocking(value) {
		return noLockEnvVar
	}

	return ""
}

// earlyNoLockSource is noLockSource for the startup migration, which runs
// before the preset options are registered. An option unknown at that point
// directly before --no-lock may take it as its value, so locking stays on
// until commandLocker decides with every option known.
func earlyNoLockSource(
	root *cobra.Command, args []string, lookupEnv func(string) (string, bool),
) string {
	if noLockMayBeAValue(root, args) {
		return ""
	}

	return noLockSource(root, args, lookupEnv)
}

// noLockMayBeAValue reports whether --no-lock follows an option that the
// command args select does not know, without a value of its own.
func noLockMayBeAValue(root *cobra.Command, args []string) bool {
	flags, _ := noLockFlagSet(root, args)
	for index, arg := range args {
		if arg == "--" {
			return false
		}
		if index == 0 || (arg != noLockFlag && !strings.HasPrefix(arg, noLockFlag+"=")) {
			continue
		}
		if previous := args[index-1]; !knownOptionOrValue(flags, previous) {
			return true
		}
	}

	return false
}

// knownOptionOrValue reports whether arg is not an option, carries its own
// value, or is an option in flags.
func knownOptionOrValue(flags *pflag.FlagSet, arg string) bool {
	if !strings.HasPrefix(arg, "-") || arg == "-" || strings.Contains(arg, "=") {
		return true
	}
	if name, long := strings.CutPrefix(arg, "--"); long {
		return flags.Lookup(name) != nil
	}

	return flags.ShorthandLookup(arg[len(arg)-1:]) != nil
}

// commandLocker returns ctx with the locker for the command once every option
// is registered, which differs from the startup migration's locker only if
// an option registered later took --no-lock as its value or left it an
// option of its own.
func commandLocker(
	ctx context.Context, early, final, command string, stderr io.Writer,
) context.Context {
	if final == early {
		return ctx
	}
	locker := selectLocker(final, stderr)
	locker.SetCommand(command)

	return locking.NewContext(ctx, locker)
}

// noLockFlagSet copies the flags of the command that args select into a new
// flag set, so parsing args there leaves the command's own flag values to
// Cobra. It returns the flag set and the variable that receives --no-lock.
func noLockFlagSet(root *cobra.Command, args []string) (*pflag.FlagSet, *bool) {
	cmd, _, err := root.Find(args)
	if err != nil {
		cmd = root
	}
	var noLock bool
	flags := pflag.NewFlagSet(root.Name(), pflag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.ParseErrorsAllowlist.UnknownFlags = true
	flags.BoolVar(&noLock, noLockFlagName, false, "")
	flags.BoolP("help", "h", false, "")
	copyFlag := func(flag *pflag.Flag) {
		if flags.Lookup(flag.Name) != nil ||
			(flag.Shorthand != "" && flags.ShorthandLookup(flag.Shorthand) != nil) {
			return
		}
		flags.AddFlag(&pflag.Flag{
			Name:        flag.Name,
			Shorthand:   flag.Shorthand,
			NoOptDefVal: flag.NoOptDefVal,
			Value:       ignoredFlagValue{},
		})
	}
	cmd.Flags().VisitAll(copyFlag)
	for parent := cmd.Parent(); parent != nil; parent = parent.Parent() {
		parent.PersistentFlags().VisitAll(copyFlag)
	}

	return flags, &noLock
}

// ignoredFlagValue accepts any value for a flag that noLockSource only
// needs to recognise.
type ignoredFlagValue struct{}

func (ignoredFlagValue) String() string   { return "" }
func (ignoredFlagValue) Set(string) error { return nil }
func (ignoredFlagValue) Type() string     { return "value" }

// logLocksDirSetting reports the locks folder that the user set, unless
// locking is disabled and no lock uses it, or the system rejects the setting
// with an error of its own.
func logLocksDirSetting(
	ctx context.Context, goos string, lookupEnv func(string) (string, bool),
) {
	dir, ok := lookupEnv(locking.LocksDirEnvVar)
	if !ok || dir == "" || goos == "windows" ||
		locking.FromContext(ctx) == locking.NewDisabledLocker() {
		return
	}
	slog.Info(locking.LocksDirEnvVar+" is set, so launcher locks use the folder it names",
		"path", dir)
}

func envDisablesLocking(value string) bool {
	value = strings.TrimSpace(value)

	return value == "1" || strings.EqualFold(value, "true")
}

// selectLocker returns the disabled locker with a warning naming source, or
// the operating system locker if source is empty. The warning reaches stderr
// at once, ahead of the startup migration's output.
func selectLocker(source string, stderr io.Writer) locking.Locker {
	if source == "" {
		return locking.NewOSLocker()
	}
	addTerminalNotice("Warning: " + source + " is set, so this command runs without " +
		"launcher locks. Launcher commands that run at the same time can corrupt " +
		"the deployment state.")
	writeTerminalNotices(stderr)

	return locking.NewDisabledLocker()
}
