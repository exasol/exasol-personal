## Context

`exasol connect` already creates a table from a local Parquet file: it imports the file into a
uniquely named staging table through exasol-driver-go and then runs the user's own
`CREATE [OR REPLACE] TABLE <target> AS SELECT * FROM <staging>`. The driver accepts only schema
names made of identifier characters and file paths made of ASCII letters, digits, spaces and
`: < > / . _ - ~`, and it only learns the path from the SQL text, so the launcher cannot pass other
paths through it.

## Decisions

**Reuse the staging-table import.** The command opens a connection the same way as
`exasol connect` and calls the existing table creation directly instead of building and parsing a
statement, so a failed import leaves an existing table unchanged and the required privileges stay
those documented for the statement. `exasol connect` keeps its execution path and error messages.

**Read `--table` with SQL identifier rules.** The value is tokenized with the statement tokenizer:
an unquoted name is upper-cased and a double-quoted name keeps its spelling. A schema is required,
because a new session has no current schema and the launcher has no connection profile to supply
one, as `bq load` requires a dataset.

**Fail when the schema does not exist.** Before importing, the command looks the schema up and
fails with an error naming it and the `CREATE SCHEMA` statement. Creating it would need the
`CREATE SCHEMA` privilege beyond the user's own `CREATE TABLE` and would turn a typo into a stray
schema; comparable tools such as `bq load`, DuckDB and Spark create tables but never schemas.

**Name the command's flag in its errors.** The existing-table error is a typed error whose message
in `exasol connect` stays unchanged; the command reports it with `--replace` as the fix.

**Upper-case columns on request.** By default, columns keep the Parquet names, as in
`exasol connect` and the database's inference for object storage. `--upper-case-columns` selects
the driver's naming, which upper-cases names, replaces characters other than ASCII letters and
digits with `_`, prefixes a leading digit with `_` and numbers duplicates.

**Convert Windows separators.** On Windows the command converts `\` to `/`, which Windows accepts,
and leaves relative paths relative so the current directory does not add characters to the path.

**Report the result in the command layer.** The library returns the schema, table and row count;
text output prints one line and `--json` prints one document with the same fields.

## Risks / Trade-offs

- Paths with other characters, such as `(` or non-ASCII letters, stay rejected until the driver
  accepts them. Running the command from the file's folder with a relative path avoids the
  restriction for folder names; the file name itself must use the supported characters.
- A schema name that needs quoting for characters other than letters, digits and underscores is
  rejected by the driver.
- The import runs over the database connection, so files imported into a cloud deployment are
  uploaded over the network.
