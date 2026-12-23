// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/exasol/exasol-personal/internal/approval"
	"github.com/exasol/exasol-personal/internal/bucketfs"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/spf13/cobra"
)

const (
	bucketFlagName = "bucket"

	filesCmdShortDesc = "Manage files in BucketFS"
	filesCmdLongDesc  = filesCmdShortDesc + `

List, upload, download, and delete files in a BucketFS bucket of the deployment.
Paths are relative to the bucket selected with --bucket, which defaults to
bfsdefault/default. A path in the form SQL and UDFs use,
/buckets/<service>/<bucket>/<path>, selects its own bucket.

Local deployments store buckets in the deployment directory, so these commands
also work while the database is stopped, and any bucket name can be used. Cloud
deployments are accessed through the BucketFS HTTPS service with the
credentials stored in secrets.json, which cover bfsdefault/default.`
)

type filesOptions struct {
	Bucket string
	All    bool
}

var filesOpts = filesOptions{}

const windowsGOOS = "windows"

var filesCmd = &cobra.Command{
	Use:     "files",
	Aliases: []string{"fs"},
	Short:   filesCmdShortDesc,
	Long:    filesCmdLongDesc,
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return cmd.Help()
	},
}

var filesListCmd = &cobra.Command{
	Use:   "ls [<path>]",
	Short: "List files in a bucket",
	Long: "List the files in a bucket, or the files at or below <path>.\n\n" +
		"Files the database installs below EXASolution-<version>/ are hidden\n" +
		"unless --all is given.",
	Example: `  exasol files ls
  exasol files ls vs
  exasol files ls --json /buckets/bfsdefault/default`,
	Args:         cobra.MaximumNArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		arg := ""
		if len(args) > 0 {
			arg = args[0]
		}
		bucket, prefix, err := resolveBucketfsArg(cmd, arg, bucketfs.ResolvePrefix)
		if err != nil {
			return err
		}

		var paths []string
		err = deploy.WithBucket(commonFlags.Deployment(), bucket, nil,
			func(backend bucketfs.Backend) error {
				all, err := backend.List(cmd.Context())
				paths = filterListing(all, prefix, filesOpts.All)

				return err
			})
		if err != nil {
			return err
		}

		return renderBucketfsListing(paths)
	},
}

var filesUploadCmd = &cobra.Command{
	Use:   "upload <local-file> [<path>]",
	Short: "Upload a file to a bucket",
	Long: "Upload a local file to <path> in a bucket, replacing an existing file.\n\n" +
		"Without <path>, or with a <path> ending in '/', the file keeps its name.\n" +
		"The command prints the path under which SQL and UDFs read the file.",
	Example: `  exasol files upload ./adapter.jar
  exasol files upload ./adapter.jar vs/
  exasol files upload ./driver.jar jdbc/driver.jar --bucket bfsdefault/libs`,
	Args:         cobra.RangeArgs(1, 2), //nolint:mnd
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		source := args[0]
		target := ""
		if len(args) > 1 {
			target = args[1]
		}
		if target == "" || strings.HasSuffix(target, "/") {
			target += filepath.Base(source)
		}

		bucket, path, err := resolveBucketfsArg(cmd, target, bucketfs.ResolvePath)
		if err != nil {
			return err
		}
		if err := refuseSystemPath(path); err != nil {
			return err
		}

		err = deploy.WithBucket(commonFlags.Deployment(), bucket,
			confirmArchiveDirectory(cmd, bucket, "Replacing"),
			func(backend bucketfs.Backend) error {
				return bucketfs.UploadFile(cmd.Context(), backend, source, path)
			})
		if err != nil {
			return err
		}

		addTerminalOutput(bucket.InDatabasePath(path))

		return nil
	},
}

var filesDownloadCmd = &cobra.Command{
	Use:   "download <path> [<local-file>]",
	Short: "Download a file from a bucket",
	Long: "Download the file at <path> in a bucket to <local-file>, replacing an existing\n" +
		"file once the download completes. Without <local-file>, or when it is a\n" +
		"directory, the file keeps its name.",
	Example: `  exasol files download vs/adapter.jar
  exasol files download /buckets/bfsdefault/default/vs/adapter.jar ./backup.jar`,
	Args:         cobra.RangeArgs(1, 2), //nolint:mnd
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		target := "."
		if len(args) > 1 {
			target = args[1]
		}

		bucket, path, err := resolveBucketfsArg(cmd, args[0], bucketfs.ResolvePath)
		if err != nil {
			return err
		}

		var written string
		err = deploy.WithBucket(commonFlags.Deployment(), bucket, nil,
			func(backend bucketfs.Backend) error {
				var downloadErr error
				written, downloadErr = bucketfs.DownloadFile(cmd.Context(), backend, path, target)

				return downloadErr
			})
		if err != nil {
			return describeBucketfsError(err, bucket, path)
		}

		addTerminalOutput(fmt.Sprintf("Downloaded %s to %s", bucket.InDatabasePath(path), written))

		return nil
	},
}

var filesRemoveCmd = &cobra.Command{
	Use:          "rm <path>",
	Short:        "Delete a file from a bucket",
	Long:         "Delete the file at <path> in a bucket.",
	Example:      `  exasol files rm vs/adapter.jar`,
	Args:         cobra.ExactArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		bucket, path, err := resolveBucketfsArg(cmd, args[0], bucketfs.ResolvePath)
		if err != nil {
			return err
		}
		if err := refuseSystemPath(path); err != nil {
			return err
		}

		err = deploy.WithBucket(commonFlags.Deployment(), bucket, nil,
			func(backend bucketfs.Backend) error {
				return backend.Delete(cmd.Context(), path)
			})
		if err != nil {
			return describeBucketfsError(err, bucket, path)
		}

		addTerminalOutput("Deleted " + bucket.InDatabasePath(path))

		return nil
	},
}

func confirmArchiveDirectory(
	cmd *cobra.Command,
	bucket bucketfs.Bucket,
	action string,
) bucketfs.ConfirmDirectoryChange {
	return func(path string) error {
		directory := bucket.InDatabasePath(path) + "/"
		mode := rootOpts.ApprovalMode()
		switch mode {
		case approval.ModeApprove:
			return nil
		case approval.ModePrompt:
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(),
				"%s %q will delete all files currently in it. Continue? [y/N]: ",
				action, directory)
			answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return fmt.Errorf("failed to read approval: %w", err)
			}
			if confirmYes(answer) {
				return nil
			}

			return fmt.Errorf("change canceled for %q", directory)
		case approval.ModeNonInteractive:
			retry := bucketfsRetryCommand(os.Args[1:], runtime.GOOS == windowsGOOS)
			addTerminalCallToAction("To proceed, run:\n  " + retry)

			return fmt.Errorf(
				"%s %q requires approval because it will delete all files currently in it",
				action, directory,
			)
		default:
			return fmt.Errorf("unrecognised approval mode %q", mode)
		}
	}
}

func bucketfsRetryCommand(args []string, windows bool) string {
	insertAt := slices.Index(args, "--")
	if insertAt < 0 {
		insertAt = len(args)
	}
	args = slices.Insert(slices.Clone(args), insertAt, "--auto-approve")
	quoted := make([]string, len(args))
	for index, arg := range args {
		quoted[index] = quoteBucketfsShellArg(arg, windows)
	}
	command := "exasol " + strings.Join(quoted, " ")
	if !windows {
		return command
	}

	powershell := "PowerShell: " + command
	for index, arg := range args {
		// cmd.exe can expand environment variables even inside double quotes.
		if strings.ContainsAny(arg, "%!\"\r\n") {
			return powershell + "\n  Command Prompt (cmd.exe): rerun the original command " +
				"with --auto-approve before any -- separator."
		}
		if quoted[index] == arg {
			continue
		}
		tail := len(arg) - len(strings.TrimRight(arg, `\`))
		quoted[index] = `"` + arg + strings.Repeat(`\`, tail) + `"`
	}

	return powershell + "\n  Command Prompt (cmd.exe): exasol " + strings.Join(quoted, " ")
}

func quoteBucketfsShellArg(arg string, windows bool) string {
	const bareShellCharacters = "abcdefghijklmnopqrstuvwxyz" +
		"ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_/.:="
	if arg != "" && !strings.ContainsFunc(arg, func(character rune) bool {
		return !strings.ContainsRune(bareShellCharacters, character)
	}) {
		return arg
	}
	if windows {
		return "'" + strings.ReplaceAll(arg, "'", "''") + "'"
	}

	return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
}

type filesResolver func(
	selected bucketfs.Bucket, explicit bool, arg string,
) (bucketfs.Bucket, string, error)

func resolveBucketfsArg(
	cmd *cobra.Command,
	arg string,
	resolve filesResolver,
) (bucketfs.Bucket, string, error) {
	selected, err := bucketfs.ParseBucket(filesOpts.Bucket)
	if err != nil {
		return bucketfs.Bucket{}, "", err
	}

	return resolve(selected, cmd.Flags().Changed(bucketFlagName), arg)
}

func refuseSystemPath(path string) error {
	if bucketfs.IsSystemPath(path) {
		return fmt.Errorf("cannot change %s: %w", path, bucketfs.ErrSystemPath)
	}

	return nil
}

func describeBucketfsError(err error, bucket bucketfs.Bucket, path string) error {
	if errors.Is(err, bucketfs.ErrNotFound) {
		return fmt.Errorf("%s does not exist in bucket %s", path, bucket)
	}

	return err
}

func filterListing(paths []string, prefix string, includeSystem bool) []string {
	filtered := []string{}
	for _, path := range paths {
		if !bucketfs.HasPrefix(path, prefix) {
			continue
		}
		if !includeSystem && bucketfs.IsSystemPath(path) {
			continue
		}
		filtered = append(filtered, path)
	}

	return filtered
}

type filesListJSONItem struct {
	Path string `json:"path"`
}

func renderBucketfsListing(paths []string) error {
	if commonFlags.OutputJson {
		items := make([]filesListJSONItem, 0, len(paths))
		for _, path := range paths {
			items = append(items, filesListJSONItem{Path: path})
		}

		return addJSONTerminalOutput(items)
	}

	addTerminalOutput(strings.Join(paths, "\n"))

	return nil
}

func registerBucketFlag(cmd *cobra.Command) {
	cmd.Flags().StringVar(
		&filesOpts.Bucket,
		bucketFlagName,
		bucketfs.DefaultBucketID().String(),
		"Bucket to use, as <service>/<bucket>",
	)
}

// nolint: gochecknoinits
func init() {
	for _, cmd := range []*cobra.Command{
		filesListCmd, filesUploadCmd, filesDownloadCmd, filesRemoveCmd,
	} {
		requireDefaultDeploymentCompatibility(cmd)
		requireInitializedDeploymentDir(cmd)
		registerDeploymentDirFlag(cmd, commonFlags)
		registerBucketFlag(cmd)
		filesCmd.AddCommand(cmd)
	}
	requireNoDeploymentLock(filesCmd)
	requireDeploymentLock(filesListCmd, locking.Shared)
	requireDeploymentLock(filesDownloadCmd, locking.Shared)
	requireDeploymentLock(filesUploadCmd, locking.Exclusive)
	requireDeploymentLock(filesRemoveCmd, locking.Exclusive)
	registerOutputFlags(filesListCmd, commonFlags)
	filesListCmd.Flags().BoolVar(
		&filesOpts.All, "all", false,
		"Include files the database installs below EXASolution-<version>/",
	)

	rootCmd.AddCommand(filesCmd)
}
