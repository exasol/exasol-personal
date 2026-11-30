## Why

Creating a table from a local Parquet file needs one exact SQL statement in `exasol connect`, which
users have to know and type correctly. The exasol-driver-go
maintainers declined to support further statement shapes, so the SQL route will not get easier
(SPOT-33375).

## What Changes

- New `exasol import <file> --table <schema>.<table> [--replace]` command that creates a table
  from a local Parquet file, with column names and types taken from the file, without writing SQL.
- `--table` follows SQL identifier rules: unquoted names are upper-cased and double-quoted names
  keep their exact spelling.
- A missing schema, a table name without a schema, and an existing table without `--replace` fail
  with errors that name the fix.
- `--upper-case-columns` names columns in upper case, so queries need no quotes except for reserved
  words.
- On Windows, paths with `\` separators are accepted.
- `--json` reports the created table and the number of imported rows.
- The user documentation and the changelog describe the command.

## Capabilities

### Modified Capabilities

- `local-parquet-import`: adds creating a table from a local Parquet file with the `exasol import`
  command.

## Impact

- New `exasol import` command; it reuses the staging-table import of `exasol connect`.
- No change to `exasol connect` or its statements.
