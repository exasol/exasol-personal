// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"testing"

	connecttypes "github.com/exasol/exasol-personal/internal/connect/types"
	"github.com/stretchr/testify/require"
)

func TestImportCommandErrorNamesReplaceAndAppendFlagsForExistingTable(t *testing.T) {
	t.Parallel()

	// Given
	err := fmt.Errorf("import: %w", &connecttypes.TableExistsError{Table: `"DEMO"."SALES"`})

	// When
	reported := importCommandError(err)

	// Then
	require.EqualError(t, reported, `table "DEMO"."SALES" already exists; `+
		`use --replace to replace it or --append to add the rows`)
}

func TestImportCommandErrorKeepsOtherErrors(t *testing.T) {
	t.Parallel()

	// Given
	err := errors.New("cannot open local Parquet file")

	// When
	reported := importCommandError(err)

	// Then
	require.Same(t, err, reported)
}

func TestDisplayIdentifierQuotesOnlyWhenNeeded(t *testing.T) {
	t.Parallel()

	for input, expected := range map[string]string{
		"SALES":      "SALES",
		"SALES_2024": "SALES_2024",
		"Sales":      `"Sales"`,
		"Sales 2024": `"Sales 2024"`,
		`a"b`:        `"a""b"`,
		"VERKÄUFE":   `"VERKÄUFE"`,
	} {
		require.Equal(t, expected, displayIdentifier(input), input)
	}
}
