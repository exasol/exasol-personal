// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package types

import "context"

//go:generate go tool counterfeiter -generate

// QueryResulter describes a query result.
type QueryResulter interface {
	ColumnNames() []string
	Rows() [][]string
	Values() [][]any
	StatementType() StatementType
	RowsAffected() int64
	// Truncated reports whether more rows were available than are returned by
	// Rows, because retrieval was capped by a row limit.
	Truncated() bool
}

// Databaser describes an interface for interacting with a running database instance.
// It provides methods for establishing SQL connections and executing queries.
type Databaser interface {
	Connect(ctx context.Context) error
	// Exec runs query and returns its result. maxRows caps the number of rows
	// retrieved and returned; a value of 0 means unlimited.
	Exec(ctx context.Context, query string, maxRows int) (QueryResulter, error)
	CreateTableFromLocalParquet(ctx context.Context, table *LocalParquetTable) (int64, error)
	Close() error
}

// LineReader describes an interactive shell input reader.
//
//counterfeiter:generate . LineReader
type LineReader interface {
	Readline() (string, error)
	Close() error
}

// TableFormatter describes a way to format an ASCII table.
type TableFormatter interface {
	SetHeader(header []string)
	SetRows(rows [][]string) error
	Render() error
}
