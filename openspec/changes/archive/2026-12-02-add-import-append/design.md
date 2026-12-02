## Context

`exasol import` imports the file into a uniquely named staging table and then creates the target
with `CREATE [OR REPLACE] TABLE <target> AS SELECT * FROM <staging>`, so a failed import leaves no
half-created table. The staging table lives in the target schema and belongs to the schema owner,
so in another user's schema the import needs the `CREATE`, `INSERT`, `SELECT` and `DROP ANY TABLE`
privileges.

## Decisions

**Append directly to an existing table.** With `--append` and an existing target, the command runs
one `IMPORT INTO <target> FROM LOCAL PARQUET FILE` on the session instead of using the staging
table. The user then needs only the `IMPORT` privilege and the right to insert into the table, and a
failed import, for example on a value that does not fit the column type, leaves the table unchanged
because the statement adds all rows or none. The statement is run directly rather than through the
driver's import helper, which logs a warning for every existing table.

**Match columns by position.** The database matches Parquet columns to table columns by position,
as exapump's `upload` does. The file must have as many columns as the table, in the same order;
column names are not compared, so `--upper-case-columns` has no effect when appending. Matching by
name would need the file's column names before the import, which the driver does not expose, and
reading them ourselves would add a direct Parquet dependency.

**Explain failed appends.** A failed append names the table and shows the database message
without the driver's wrapping. For data errors (`ETL-` codes, such as a column count or type that
does not fit) it adds the column rules, which is the usual cause; other errors, such as missing
privileges, get no such hint.

**Create a missing table.** `--append` on a missing table creates it as without the flag, so a
recurring load needs one command from the first run on, as with exapump's `upload`.

**Keep the flags exclusive.** `--append` with `--replace` fails before connecting.

## Risks / Trade-offs

- A file whose columns are in another order than the table's is appended into the wrong columns
  when the types fit; the documentation states the order requirement.
- If another session creates the table between the existence check and the create, the create
  fails with the database's error and the user can rerun with `--append`.
- Rerunning an append adds the rows again; there is no duplicate detection.
