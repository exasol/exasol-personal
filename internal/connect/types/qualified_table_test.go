// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package types

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseQualifiedTableAppliesIdentifierRules(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name, input, schema, table string
	}{
		{"unquoted names are upper-cased", "demo.sales", "DEMO", "SALES"},
		{"spaces around the dot", " demo . sales ", "DEMO", "SALES"},
		{"quoted table keeps its spelling", `DEMO."Sales 2024"`, "DEMO", "Sales 2024"},
		{"quoted schema keeps its case", `"demo".sales`, "demo", "SALES"},
		{"escaped quote", `demo."a""b"`, "DEMO", `a"b`},
		{"dot inside quotes", `demo."a.b"`, "DEMO", "a.b"},
		{"non-ASCII letters", "daten.verkäufe", "DATEN", "VERKÄUFE"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			// When
			parsed, err := ParseQualifiedTable(test.input)

			// Then
			require.NoError(t, err)
			require.Equal(t, QualifiedTable{Schema: test.schema, Table: test.table}, parsed)
		})
	}
}

func TestParseQualifiedTableRequiresSchema(t *testing.T) {
	t.Parallel()

	for _, input := range []string{"sales", `"Sales"`} {
		// When
		_, err := ParseQualifiedTable(input)

		// Then
		require.ErrorIs(t, err, ErrInvalidQualifiedTable)
		require.ErrorContains(t, err, "needs a schema, use <schema>.<table>")
	}
}

func TestParseQualifiedTableRejectsMalformedNames(t *testing.T) {
	t.Parallel()

	for _, input := range []string{
		"",
		"demo.",
		".sales",
		"a.b.c",
		"demo.sales;",
		`demo."unterminated`,
		`demo.""`,
		"demo.'sales'",
		"demo.1sales",
		"demo." + strings.Repeat("a", maxIdentifierLength+1),
	} {
		t.Run(input, func(t *testing.T) {
			t.Parallel()

			// When
			_, err := ParseQualifiedTable(input)

			// Then
			require.ErrorIs(t, err, ErrInvalidQualifiedTable)
			require.ErrorContains(t, err, "use <schema>.<table>")
		})
	}
}
