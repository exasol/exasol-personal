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
// locking is disabled and no lock uses it.
func logLocksDirSetting(ctx context.Context, lookupEnv func(string) (string, bool)) {
	dir, ok := lookupEnv(locking.LocksDirEnvVar)
	if !ok || dir == "" || locking.FromContext(ctx) == locking.NewDisabledLocker() {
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
