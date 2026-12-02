// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package connect

import (
	"context"
	"path/filepath"

	"github.com/exasol/exasol-personal/internal/config"
	generaltypes "github.com/exasol/exasol-personal/internal/connect/types"
)

type ImportOpts struct {
	Username                   string
	Password                   string
	InsecureSkipCertValidation bool
	Path                       string
	Schema                     string
	Table                      string
	Replace                    bool
	Append                     bool
	UpperCaseColumns           bool
}

type ImportResult struct {
	Schema       string `json:"schema"`
	Table        string `json:"table"`
	RowsImported int64  `json:"rowsImported"`
}

// ImportParquet creates or appends to a table from a local Parquet file.
func ImportParquet(
	ctx context.Context,
	opts *ImportOpts,
	deployment config.DeploymentDir,
	connectionInfo *config.ConnectionInfo,
) (ImportResult, error) {
	database, err := connectToDatabase(ctx, deployment, connectionInfo, &Opts{
		Username:                   opts.Username,
		Password:                   opts.Password,
		InsecureSkipCertValidation: opts.InsecureSkipCertValidation,
	}, nil)
	if err != nil {
		return ImportResult{}, err
	}
	defer database.Close()

	return createImportedTable(ctx, database, opts)
}

func createImportedTable(
	ctx context.Context,
	database generaltypes.Databaser,
	opts *ImportOpts,
) (ImportResult, error) {
	rows, err := database.CreateTableFromLocalParquet(ctx, &generaltypes.LocalParquetTable{
		Schema:           opts.Schema,
		Table:            opts.Table,
		Path:             filepath.ToSlash(opts.Path),
		Replace:          opts.Replace,
		Append:           opts.Append,
		UpperCaseColumns: opts.UpperCaseColumns,
	})
	if err != nil {
		return ImportResult{}, err
	}

	return ImportResult{Schema: opts.Schema, Table: opts.Table, RowsImported: rows}, nil
}
