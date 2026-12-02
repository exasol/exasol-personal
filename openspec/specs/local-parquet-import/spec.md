# local-parquet-import Specification

## Purpose
Define the expected behavior and guarantees for importing client-local Parquet files via `exasol connect`.
## Requirements
### Requirement: Import a client-local Parquet file

The system SHALL allow `exasol connect` to execute `IMPORT FROM LOCAL PARQUET` statements that read a Parquet file from the client filesystem and load its rows into the connected Exasol database.

#### Scenario: Import a local Parquet file through the SQL client

- **WHEN** a running deployment is connected with `exasol connect` and given a valid `IMPORT FROM LOCAL PARQUET` statement referencing a client-local file
- **THEN** the command completes successfully
- **AND** the imported table contains the rows from that file

#### Scenario: Missing local Parquet file

- **WHEN** a local Parquet import references a file that does not exist on the client filesystem
- **THEN** the command exits unsuccessfully with an error
- **AND** it does not report a successful import

### Requirement: Create a table from a local Parquet file with an inferred schema

`exasol connect` SHALL execute `CREATE [OR REPLACE] TABLE <schema>.<table> AS (IMPORT FROM LOCAL
PARQUET FILE '<path>')` by creating the table with columns derived from the client-local Parquet
file's metadata and importing the file's rows into it. Column names SHALL be the Parquet column
names. Unquoted schema and table names SHALL be upper-cased.

#### Scenario: Create a new table from a local Parquet file

- **WHEN** the statement names a schema that exists, a table that does not exist, and a readable local Parquet file
- **THEN** the command succeeds
- **AND** the table exists with one column per Parquet column, named as in the file
- **AND** the table contains the rows from that file

#### Scenario: Replace an existing table

- **WHEN** the statement uses `CREATE OR REPLACE TABLE` and the table already exists
- **THEN** the command succeeds
- **AND** the table has the file's columns and contains only the rows from that file

#### Scenario: Table already exists without OR REPLACE

- **WHEN** the statement uses `CREATE TABLE` and the table already exists
- **THEN** the command exits unsuccessfully with an error stating that the table exists
- **AND** the existing table keeps its columns and rows

#### Scenario: Missing local Parquet file

- **WHEN** the statement references a file that does not exist on the client filesystem
- **THEN** the command exits unsuccessfully with an error naming the file
- **AND** no table is created and an existing table is left unchanged

#### Scenario: Import fails

- **WHEN** the file cannot be imported, for example because it is not a valid Parquet file
- **THEN** the command exits unsuccessfully with an error
- **AND** no table is created and an existing table keeps its columns and rows

#### Scenario: Unsupported characters in the file path

- **WHEN** the file path contains characters other than ASCII letters, digits, spaces and `: < > / . _ - ~`
- **THEN** the command exits unsuccessfully with an error naming the supported characters
- **AND** no table is created and an existing table is left unchanged

### Requirement: Reject unsupported table creation from local Parquet files

`exasol connect` SHALL reject a statement that starts with `CREATE [OR REPLACE] TABLE` and contains
a local Parquet import in any shape other than the supported one, with an error that names the
supported form, before sending the statement to the database. The check SHALL consider only
keywords outside comments and string literals.

#### Scenario: Local Parquet import inside a subselect

- **WHEN** the user runs `CREATE TABLE s.t AS SELECT * FROM (IMPORT FROM LOCAL PARQUET FILE '/data/f.parquet')`
- **THEN** the command exits unsuccessfully
- **AND** the error names `CREATE [OR REPLACE] TABLE <schema>.<table> AS (IMPORT FROM LOCAL PARQUET FILE '<path>')`

#### Scenario: Keywords inside a literal

- **WHEN** a `CREATE TABLE ... AS SELECT` statement contains `LOCAL PARQUET` only inside a string literal or comment
- **THEN** the statement is executed by the database as before

### Requirement: Create a table from a local Parquet file with the import command

`exasol import <path> --table <schema>.<table>` SHALL create the table with columns derived from the
client-local Parquet file's metadata and import the file's rows into it, with column names as in the
file, or in upper case with `--upper-case-columns`. In `--table`, unquoted names SHALL be upper-cased and double-quoted names SHALL keep their
spelling. `--replace` SHALL replace an existing table. `--append` SHALL add the file's rows to an
existing table, matching columns by position, and SHALL create the table when it does not exist. On
Windows, the path SHALL accept `\` as the folder separator.

#### Scenario: Create a new table

- **WHEN** the user runs `exasol import` with a readable local Parquet file and `--table` naming an existing schema and a new table
- **THEN** the command succeeds and reports the table and the number of imported rows
- **AND** the table has one column per Parquet column, named as in the file, and contains the file's rows

#### Scenario: Upper-case column names

- **WHEN** the user passes `--upper-case-columns`
- **THEN** each column name is the Parquet column name in upper case, with characters other than ASCII letters and digits replaced by `_`

#### Scenario: Quoted table name

- **WHEN** `--table` names the table in double quotes, such as `DEMO."Sales 2024"`
- **THEN** the created table has exactly the quoted name

#### Scenario: Replace an existing table

- **WHEN** the table exists and the user passes `--replace`
- **THEN** the command succeeds
- **AND** the table has the file's columns and contains only the file's rows

#### Scenario: Table already exists without replace or append

- **WHEN** the table exists and the user passes neither `--replace` nor `--append`
- **THEN** the command exits unsuccessfully with an error stating that the table exists and naming `--replace` and `--append`
- **AND** the existing table keeps its columns and rows

#### Scenario: Append to an existing table

- **WHEN** the table exists with as many columns as the Parquet file, in the same order and with fitting types, and the user passes `--append`
- **THEN** the command succeeds and reports the table and the number of imported rows
- **AND** the table keeps its rows and additionally contains the file's rows, with each value in the column at the same position

#### Scenario: Append to a missing table

- **WHEN** the table does not exist and the user passes `--append`
- **THEN** the command creates the table as without `--append`

#### Scenario: Append a file that does not fit the table

- **WHEN** the user passes `--append` and the table has a different number of columns than the file, or a value does not fit its column's type
- **THEN** the command exits unsuccessfully with an error naming the table and stating that the file must have the same number of columns as the table, in the same order
- **AND** the table keeps its columns and rows

#### Scenario: Append with only the right to insert

- **WHEN** the user passes `--append`, `--username` and `--password` of a database user with the `IMPORT` privilege and the right to insert into the existing table, but no right to create tables
- **THEN** the file's rows are added to the table

#### Scenario: Append and replace together

- **WHEN** the user passes both `--append` and `--replace`
- **THEN** the command exits unsuccessfully with an error naming both flags

#### Scenario: Schema does not exist

- **WHEN** `--table` names a schema that does not exist
- **THEN** the command exits unsuccessfully with an error naming the schema and the `CREATE SCHEMA` statement
- **AND** the schema still does not exist

#### Scenario: Table name without a schema

- **WHEN** `--table` names only a table
- **THEN** the command exits unsuccessfully with an error showing the `<schema>.<table>` form

#### Scenario: Import fails

- **WHEN** the file is missing or cannot be imported, for example because it is not a valid Parquet file
- **THEN** the command exits unsuccessfully with an error
- **AND** no table is created and an existing table keeps its columns and rows

#### Scenario: Unsupported characters in the file path

- **WHEN** the file path contains characters other than ASCII letters, digits, spaces, `: < > / . _ - ~` and, on Windows, `\`
- **THEN** the command exits unsuccessfully with an error naming the supported characters

#### Scenario: Import as another database user

- **WHEN** the user passes `--username` and `--password` of a database user allowed to create tables in the schema
- **THEN** the table is created and filled through that user's session

#### Scenario: JSON output

- **WHEN** the user passes `--json` and the import succeeds
- **THEN** stdout contains only one JSON document with the schema, the table and the number of imported rows

