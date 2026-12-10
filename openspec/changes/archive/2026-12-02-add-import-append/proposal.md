## Why

`exasol import` can only create or replace a table, so loading a new Parquet file into an existing
table, such as a daily extract, needs SQL in `exasol connect`. exapump's `upload` already adds rows
to existing tables, and aligning with it eases a later integration (SPOT-33375).

## What Changes

- `exasol import` gets `--append`, which adds the file's rows to an existing table and creates the
  table when it does not exist.
- Appending to an existing table matches columns by position, as exapump does, and needs only the
  `IMPORT` privilege and the right to insert into the table.
- A failed append names the table and, when the file does not fit the table, the column rules.
- `--append` and `--replace` cannot be combined.
- The existing-table error names both `--replace` and `--append`.
- The user documentation and the changelog describe the flag.

## Capabilities

### Modified Capabilities

- `local-parquet-import`: `exasol import` can append to an existing table.

## Impact

- `exasol import` only; creating a table still uses the staging-table import.
- No change to `exasol connect` or its statements.
