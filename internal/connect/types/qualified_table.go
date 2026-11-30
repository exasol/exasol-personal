// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package types

import (
	"errors"
	"fmt"
)

const qualifiedTableForm = "<schema>.<table>, for example DEMO.SALES"

var ErrInvalidQualifiedTable = errors.New("invalid table name")

type QualifiedTable struct {
	Schema string
	Table  string
}

// ParseQualifiedTable reads <schema>.<table> with SQL identifier rules:
// unquoted names are upper-cased and double-quoted names keep their spelling.
func ParseQualifiedTable(name string) (QualifiedTable, error) {
	tokens, terminated := tokenizeSQL(name)
	if terminated && len(tokens) == 1 {
		if _, ok := identifierValue(tokens[0]); ok {
			return QualifiedTable{}, fmt.Errorf(
				"%w %q: the table name needs a schema, use %s",
				ErrInvalidQualifiedTable, name, qualifiedTableForm,
			)
		}
	}
	if terminated && len(tokens) == 3 && tokens[1].isSymbol(".") {
		schema, schemaOK := identifierValue(tokens[0])
		table, tableOK := identifierValue(tokens[2])
		if schemaOK && tableOK {
			return QualifiedTable{Schema: schema, Table: table}, nil
		}
	}

	return QualifiedTable{}, fmt.Errorf(
		"%w %q: use %s, and double quotes to keep a name's case or special characters",
		ErrInvalidQualifiedTable, name, qualifiedTableForm,
	)
}
