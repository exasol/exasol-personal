// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/exasol/exasol-personal/internal/connect"
	connecttypes "github.com/exasol/exasol-personal/internal/connect/types"
	"github.com/exasol/exasol-personal/internal/deploy"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/spf13/cobra"
)

const importCmdShortDesc = "Import a local Parquet file into a table"

const importCmdLongDesc = importCmdShortDesc + `

Create a new table from a Parquet file on this computer, with column names and
types taken from the file, and import the file's rows into it, or add the rows
to an existing table with --append. With --upper-case-columns, column names are
upper-cased and characters other than ASCII letters and digits become _, so
queries need no quotes except for reserved words such as ORDER. Nested (struct)
columns are not supported.

--table names the table as <schema>.<table>. Unquoted names are upper-cased;
enclose a name in double quotes to keep its case. A quoted table name may also
contain special characters such as spaces; a schema name may contain only
letters, digits and _. The schema must already exist. Without --replace or
--append, the command fails if the table exists. --append creates the table if
it does not exist and cannot be combined with --replace; for an existing table,
the file must have the same number of columns in the same order as the table.
Column names are ignored there, so --upper-case-columns has no effect. Running
the same append again adds the rows again. A failed import leaves an existing
table unchanged.

The file path may contain only ASCII letters, digits, spaces and the characters
: < > / . _ - ~ (and \ on Windows). For other folder names, run the command from
the file's folder and pass the file name only; for other file names, rename or
copy the file.
`

const importCmdExample = `  exasol import sales.parquet --table DEMO.SALES
  exasol import sales.parquet --table DEMO.SALES --replace
  exasol import sales-2026-12-02.parquet --table DEMO.SALES --append
  exasol import sales.parquet --table 'DEMO."Sales 2024"' --json`

var importOpts struct {
	connect.ImportOpts

	table string
}

var importCmd = &cobra.Command{
	Use:          "import <file>",
	Short:        importCmdShortDesc,
	Long:         importCmdLongDesc,
	Example:      importCmdExample,
	Args:         cobra.ExactArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if !cmd.Flags().Changed("table") {
			return errors.New("--table is required")
		}

		target, err := connecttypes.ParseQualifiedTable(importOpts.table)
		if err != nil {
			return err
		}

		opts := importOpts.ImportOpts
		opts.Path = args[0]
		opts.Schema = target.Schema
		opts.Table = target.Table

		result, err := deploy.ImportParquet(cmd.Context(), &opts, commonFlags.Deployment())
		if err != nil {
			return importCommandError(err)
		}

		if commonFlags.OutputJson {
			return addJSONTerminalOutput(result)
		}

		addTerminalOutput(fmt.Sprintf(
			"Imported %d rows into %s.%s.",
			result.RowsImported,
			displayIdentifier(result.Schema),
			displayIdentifier(result.Table),
		))

		return nil
	},
}

func importCommandError(err error) error {
	if exists, ok := errors.AsType[*connecttypes.TableExistsError](err); ok {
		return fmt.Errorf(
			"table %s already exists; use --replace to replace it or --append to add the rows",
			exists.Table,
		)
	}

	return err
}

var plainIdentifier = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func displayIdentifier(name string) string {
	if plainIdentifier.MatchString(name) {
		return name
	}

	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func registerImportFlags() {
	importCmd.Flags().StringVarP(
		&importOpts.table,
		"table", "t", "",
		"Table to create, as <schema>.<table>",
	)

	importCmd.Flags().BoolVar(
		&importOpts.Replace,
		"replace", false,
		"Replace the table if it exists",
	)

	importCmd.Flags().BoolVar(
		&importOpts.Append,
		"append", false,
		"Add the rows to the table if it exists, matching columns by position",
	)

	importCmd.MarkFlagsMutuallyExclusive("append", "replace")

	importCmd.Flags().BoolVar(
		&importOpts.UpperCaseColumns,
		"upper-case-columns", false,
		"Name columns in upper case, with _ for characters other than ASCII letters and digits",
	)

	importCmd.Flags().StringVarP(
		&importOpts.Username,
		"username", "u", "sys",
		"Database username",
	)

	importCmd.Flags().StringVarP(
		&importOpts.Password,
		"password", "p", "",
		"Database password",
	)

	importCmd.Flags().BoolVarP(
		&importOpts.InsecureSkipCertValidation,
		"insecure", "k", false,
		"Skip server certificate verification",
	)
}

// nolint: gochecknoinits
func init() {
	requireDefaultDeploymentCompatibility(importCmd)
	requireInitializedDeploymentDir(importCmd)
	requireDeploymentLock(importCmd, locking.Shared)
	registerImportFlags()
	registerDeploymentDirFlag(importCmd, commonFlags)
	registerOutputFlags(importCmd, commonFlags)
	rootCmd.AddCommand(importCmd)
}
