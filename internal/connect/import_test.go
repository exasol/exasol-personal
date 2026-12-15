// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package connect

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	generaltypes "github.com/exasol/exasol-personal/internal/connect/types"
	"github.com/stretchr/testify/require"
)

type parquetTableDatabase struct {
	stubDatabase

	tables []generaltypes.LocalParquetTable
	rows   int64
	err    error
}

func (db *parquetTableDatabase) CreateTableFromLocalParquet(
	_ context.Context, table *generaltypes.LocalParquetTable,
) (int64, error) {
	db.tables = append(db.tables, *table)

	return db.rows, db.err
}

func TestImportParquetCreatesTheRequestedTable(t *testing.T) {
	t.Parallel()

	// Given
	database := &parquetTableDatabase{rows: 3}
	path := filepath.Join("data", "sales.parquet")
	opts := &ImportOpts{
		Path: path, Schema: "DEMO", Table: "Sales 2024", Replace: true, UpperCaseColumns: true,
	}

	// When
	result, err := createImportedTable(t.Context(), database, opts)

	// Then
	require.NoError(t, err)
	require.Equal(t, ImportResult{Schema: "DEMO", Table: "Sales 2024", RowsImported: 3}, result)
	require.Equal(t, []generaltypes.LocalParquetTable{{
		Schema:           "DEMO",
		Table:            "Sales 2024",
		Path:             "data/sales.parquet",
		Replace:          true,
		UpperCaseColumns: true,
	}}, database.tables)
	require.Empty(t, database.queries)
}

func TestImportParquetAppendsOnRequest(t *testing.T) {
	t.Parallel()

	// Given
	database := &parquetTableDatabase{rows: 3}
	opts := &ImportOpts{Path: "sales.parquet", Schema: "DEMO", Table: "SALES", Append: true}

	// When
	_, err := createImportedTable(t.Context(), database, opts)

	// Then
	require.NoError(t, err)
	require.Equal(t, []generaltypes.LocalParquetTable{{
		Schema: "DEMO", Table: "SALES", Path: "sales.parquet", Append: true,
	}}, database.tables)
}

func TestImportParquetReturnsTheImportError(t *testing.T) {
	t.Parallel()

	// Given
	importErr := errors.New("import failed")
	database := &parquetTableDatabase{err: importErr}

	// When
	result, err := createImportedTable(t.Context(), database, &ImportOpts{
		Path: "sales.parquet", Schema: "DEMO", Table: "SALES",
	})

	// Then
	require.ErrorIs(t, err, importErr)
	require.Equal(t, ImportResult{}, result)
}
