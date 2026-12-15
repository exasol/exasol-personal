// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"time"

	"github.com/exasol/exasol-personal/assets/resourcedata/embedded"
	"github.com/exasol/exasol-personal/internal/approval"
	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/util"
	"github.com/exasol/exasol-personal/internal/version_check"
	"github.com/lmittmann/tint"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const rootCmdShortDesc = `Exasol Personal: https://github.com/exasol/exasol-personal`

// rootCmdLongDesc is built at startup (not a const) because it interpolates
// the launcher's default and named deployment directory paths using the
// current platform's real path conventions.
var rootCmdLongDesc = rootCmdShortDesc + fmt.Sprintf(`

Getting Started:
	To create and run an Exasol deployment, run "exasol install <infra preset name-or-path>".
	This single command initializes your deployment directory, prepares the selected infrastructure,
	and installs the database. It uses either a built-in infrastructure preset or a custom preset
	at a path you provide. Built-in presets are: local, aws, azure, exoscale, stackit, and ionos.

	Quick start: exasol install local
	Deployment lifecycle: install -> status -> connect -> stop -> start

	If you do not pass --deployment-dir and are not already inside a deployment directory,
	the Exasol Launcher uses %s. Pass --deployment-dir
	to override the active deployment directory, or pass --deployment <name> (-d <name>) to use
	%s%c<name> instead, for running more than one deployment
	side by side. --deployment-dir and --deployment cannot be used together.

	Note: Cloud presets require provider credentials in your environment.
	Use "exasol init --help", "exasol install --help", or "exasol presets list" to see the preset
	compatibility matrix.

	AI agent skills: https://github.com/exasol-labs/exasol-agent-skills`,
	defaultDeploymentDirDisplayPath(), deploymentsRootDisplayPath(), os.PathSeparator)

const (
	rootCmdExample = `  exasol install local`

	rootCmdGroupEssential = "essential"
	rootCmdGroupLifecycle = "lifecycle"
	commandInfo           = "info"
	commandList           = "list"
	logLevelInfo          = "info"
)

var logLevelMap = map[string]slog.Level{
	"debug":      slog.LevelDebug,
	logLevelInfo: slog.LevelInfo,
	"warn":       slog.LevelWarn,
	"error":      slog.LevelError,
	"":           slog.LevelInfo, // default to info
}

var ErrInvalidLogLevel = errors.New("invalid log level")

// RootFlags contains flag values that apply to every command.
//
// State is kept separate from registration, like CommonFlags, so tests can
// register against a throwaway command tree instead of the shared globals.
type RootFlags struct {
	AutoApprove bool
	NoLock      bool
}

var rootOpts = &RootFlags{}

// Set only after shared pre-run succeeds, so help and rejected commands cannot
// trigger the post-success automatic update check.
var postSuccessVersionCheckCommand *cobra.Command

const versionCheckLockTimeout = 250 * time.Millisecond

var silentVersionCheck = deploy.PerformSilentVersionCheck

// ApprovalMode resolves the flag together with terminal availability, so each
// command can respond to "nobody can be asked" on its own terms rather than
// having it collapsed into a plain refusal here.
func (flags *RootFlags) ApprovalMode() approval.Mode {
	return approval.Resolve(flags.AutoApprove, util.IsInteractiveStdin())
}

// registerAutoApproveFlag makes approval a single cross-cutting choice rather
// than a per-command one. Commands read rootOpts.ApprovalMode() instead of
// declaring their own flag, which would shadow this one where it matters.
func registerAutoApproveFlag(root *cobra.Command, state *RootFlags) {
	root.PersistentFlags().BoolVar(
		&state.AutoApprove,
		"auto-approve",
		false,
		"Approve confirmation prompts, which a run with no terminal also does "+
			"automatically except for local runtime host preparation. Input "+
			"validation and other safety checks still apply",
	)
}

var rootCmd = &cobra.Command{
	Use:           "exasol",
	Short:         rootCmdShortDesc,
	Long:          rootCmdLongDesc,
	Example:       rootCmdExample,
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
		// Root-level pre-run is the single place where we enforce cross-cutting concerns.
		// Design decision: keep this centralized so individual commands don't have to
		// remember to repeat it (and so user-visible behavior stays consistent).
		//
		// Cobra only validates flag groups (e.g. MarkFlagsMutuallyExclusive) after
		// PersistentPreRunE returns, so an invalid combination would otherwise reach
		// resolution, compatibility enforcement, deployment logging, and the
		// version-update check before being rejected. Validate here first so a
		// rejected command has no side effects. Cobra's own later call becomes a
		// harmless no-op on the success path.
		if err := cmd.ValidateFlagGroups(); err != nil {
			return err
		}
		if err := setupLogging(); err != nil {
			return err
		}
		logLocksDirSetting(cmd.Context(), runtime.GOOS, os.LookupEnv)
		if err := resolveDeploymentDirForCommand(cmd, commonFlags); err != nil {
			return err
		}
		queueDeferredPathMigrationCTAs(cmd.Context(), commonFlags.OutputJson)
		printTerminalMessages()
		deployment := commonFlags.Deployment()

		// Deployment-directory compatibility is enforced centrally and only for commands
		// that declare it via annotations.
		err := enforceDeploymentDirectoryCompatibility(cmd, deployment)
		if err != nil {
			return err
		}
		if err := acquireDeploymentLock(cmd, deployment); err != nil {
			return err
		}

		if !deploymentLogSessionStartsAfterInit(cmd) {
			if err := setupDeploymentLogSession(cmd, deployment); err != nil {
				return err
			}
		}

		postSuccessVersionCheckCommand = cmd

		return nil
	},
}

func setupLogging() error {
	var terminalHandler slog.Handler

	selectedLevel, ok := logLevelMap[commonFlags.LogLevel]
	if !ok {
		return fmt.Errorf("%w: \"%s\"", ErrInvalidLogLevel, commonFlags.LogLevel)
	}

	if term.IsTerminal(int(os.Stderr.Fd())) {
		levelVar := slog.LevelVar{}
		levelVar.Set(selectedLevel)
		// Design decision: when attached to a terminal, prefer human-friendly logs.
		terminalHandler = tint.NewTextHandler(os.Stderr, &tint.Options{
			Level: &levelVar, TimeFormat: time.DateTime,
		})
	} else {
		terminalHandler = slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
			Level: selectedLevel,
		})
	}

	slog.SetDefault(slog.New(newRoutingHandler(terminalHandler, globalDeploymentFileSink)))

	slog.Debug(
		"using log level",
		"log_level", commonFlags.LogLevel,
		"level", logLevelMap[commonFlags.LogLevel],
	)

	return nil
}

// addHelpFlag adds the help flag to the command and all its children.
func addHelpFlag(cmd *cobra.Command) {
	cmd.Flags().BoolP("help", "h", false, "Help for "+cmd.Name())

	for _, child := range cmd.Commands() {
		addHelpFlag(child)
	}
}

func Execute() error {
	// Preset resolution before Cobra parses the arguments runs again afterwards,
	// once logging honors the selected level and format.
	slog.SetDefault(slog.New(slog.DiscardHandler))
	resetTerminalMessages()
	postSuccessVersionCheckCommand = nil
	registerLogLevelFlag(rootCmd, commonFlags)
	registerAutoApproveFlag(rootCmd, rootOpts)
	registerNoLockFlag(rootCmd, rootOpts)

	// Sharing one resolver keeps command caches coherent.
	resolver, err := resource.New(resource.Options{
		Spec:  embedded.ResolvedSpec(),
		Blobs: embedded.Blobs(),
	})
	if err != nil {
		return err
	}
	ctx := resource.NewContext(context.Background(), resolver)
	noLockEarly := earlyNoLockSource(rootCmd, os.Args[1:], os.LookupEnv)
	locker := selectLocker(noLockEarly, rootCmd.ErrOrStderr())
	// Migration and flag preparation lock before Cobra parses the arguments,
	// so other launchers see the command found in the raw arguments.
	lockerCommand := rootCmd.CommandPath()
	if cmd, _, err := rootCmd.Find(os.Args[1:]); err == nil {
		lockerCommand = cmd.CommandPath()
	}
	locker.SetCommand(lockerCommand)
	ctx = locking.NewContext(ctx, locker)

	// Flag pre-registration below reads an existing deployment's manifest, so
	// migration has to finish first or the first run after upgrading resolves
	// the new, still-empty location and fails before migrating anything. Help
	// renders without touching launcher-owned paths, and shell completion
	// discards stderr, which would hide the migration report.
	if !rawArgsRequestHelp(os.Args[1:]) && !rawArgsRequestShellCompletion(os.Args[1:]) {
		ctx = runStartupPathMigration(ctx, rootCmd.ErrOrStderr())
	}

	// Register infrastructure variable flags only for commands that need them.
	// This must happen before Cobra parses arguments.
	if err := prepareInfrastructureVariableFlags(ctx, os.Args[1:]); err != nil {
		return err
	}
	if err := prepareInstallationVariableFlags(ctx, os.Args[1:]); err != nil {
		return err
	}

	if err := prepareBackendOptionFlags(ctx, os.Args[1:]); err != nil {
		return err
	}

	// Record the preset selection that preset-specific help describes; scans only when
	// help is requested.
	preparePresetHelpSelection(ctx, os.Args[1:])
	ctx = commandLocker(
		ctx, noLockEarly, noLockSource(rootCmd, os.Args[1:], os.LookupEnv),
		lockerCommand, rootCmd.ErrOrStderr(),
	)

	// Customize usage/help formatting.
	rootCmd.SetUsageTemplate(customUsageTemplate)
	rootCmd.SetHelpTemplate(
		"{{with (or .Long .Short)}}{{. | trimTrailingWhitespaces}}\n\n{{end}}{{.UsageString}}",
	)

	rootCmd.AddGroup(&cobra.Group{
		ID:    rootCmdGroupEssential,
		Title: "Essential Commands:",
	})

	rootCmd.AddGroup(&cobra.Group{
		ID:    rootCmdGroupLifecycle,
		Title: "Lifecycle Commands:",
	})

	// We add the help flag explicitly because we
	// want to have the "Usage" text be capitalized.
	addHelpFlag(rootCmd)

	err = rootCmd.ExecuteContext(ctx)
	if errors.Is(err, errSkippedWhileInUse) {
		err = nil
	}
	finishDeploymentCommand(postSuccessVersionCheckCommand, commonFlags.Deployment(), err)
	runDeploymentLogCleanup()
	printTerminalNoticesAndOutputs()
	if err == nil {
		printTerminalCallsToAction()
	}

	return err
}

// finishDeploymentCommand removes the deployment directory that a failed
// command created and releases the command's deployment lock before the
// version check, which locks the deployment on its own.
func finishDeploymentCommand(
	cmd *cobra.Command,
	deployment config.DeploymentDir,
	commandErr error,
) {
	if commandErr != nil {
		removeCreatedDeploymentDir()
	}
	createdDeploymentDirs = nil
	releaseDeploymentLock()
	maybeAddVersionUpdateHint(cmd, deployment, commandErr)
}

func maybeAddVersionUpdateHint(
	cmd *cobra.Command,
	deployment config.DeploymentDir,
	commandErr error,
) {
	if commandErr != nil || cmd == nil || cmd.Name() == "version" || cmd.Hidden {
		return
	}

	hasState, err := config.HasExasolPersonalStateFile(deployment)
	if err != nil {
		slog.Debug("launcher version update check state not available", "error", err)
		return
	}
	if !hasState {
		return
	}

	result, err := silentVersionCheckWithLock(cmd.Context(), deployment)
	if err != nil {
		slog.Debug("launcher version update check failed", "error", err)
		return
	}
	if !result.Checked || !result.UpdateAvailable {
		return
	}

	addTerminalCallToAction(fmt.Sprintf(
		"A new version of Exasol Personal is available: %s. "+
			"Run `exasol version --latest` for more details.",
		result.LatestVersion,
	))
}

// silentVersionCheckWithLock runs the version check, which records its time
// in the deployment state, only if no other launcher command uses the
// deployment.
func silentVersionCheckWithLock(
	ctx context.Context,
	deployment config.DeploymentDir,
) (version_check.SilentVersionCheckResult, error) {
	lockCtx, cancel := context.WithTimeout(ctx, versionCheckLockTimeout)
	defer cancel()

	var result version_check.SilentVersionCheckResult
	err := locking.With(lockCtx, deployment.Root(), locking.Exclusive, func() error {
		if err := config.MigrateSidecars(deployment); err != nil {
			return err
		}
		var checkErr error
		result, checkErr = silentVersionCheck(ctx, deployment, CurrentLauncherVersion)

		return checkErr
	})

	return result, err
}
