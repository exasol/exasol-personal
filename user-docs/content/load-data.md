# Load sample data

Exasol provides sample product and review data in Parquet files hosted on Amazon S3.

Run the bundled sample script from a deployment directory:

```bash
exasol connect -f sample.sql
```

For a named deployment, add `-d <name>`.

Alternatively, connect with a SQL client and run:

```sql
CREATE OR REPLACE TABLE PRODUCTS AS (
    IMPORT FROM PARQUET
    AT 'https://exasol-easy-data-access.s3.eu-central-1.amazonaws.com/sample-data/'
    FILE 'online_products.parquet'
);
```

```sql
CREATE OR REPLACE TABLE PRODUCT_REVIEWS AS (
    IMPORT FROM PARQUET
    AT 'https://exasol-easy-data-access.s3.eu-central-1.amazonaws.com/sample-data/'
    FILE 'product_reviews.parquet'
);
```

Exasol infers the table schemas from the Parquet files.

| Table | Rows | Size |
| --- | ---: | ---: |
| `PRODUCTS` | 1,000,000 | 27.3 MiB |
| `PRODUCT_REVIEWS` | 1,822,007 | 154.5 MiB |

## Import a local Parquet file

`exasol import` creates a table from a Parquet file on your computer, with column names and types
taken from the file:

```bash
exasol import sales.parquet --table DEMO.SALES
```

Add `--replace` to replace an existing table, and `--json` for a machine-readable result. Columns
keep the names from the file; with `--upper-case-columns` they are upper-cased and characters
other than ASCII letters and digits become `_`, for example `order-id` becomes `ORDER_ID`, so
queries need no quotes except for reserved words such as `"ORDER"`. Nested (struct) columns are
not supported. Unquoted names in `--table` are upper-cased; enclose a name in double quotes to
keep its case. A quoted table name may also contain special characters, for example
`--table 'DEMO."Sales 2024"'`; a schema name may contain only letters, digits and `_`. Windows
PowerShell 5.1 removes the inner quotes, so there place `--%` before the flags and escape them:
`exasol import sales.parquet --% --table "DEMO.\"Sales 2024\""`. The schema must already exist;
create it with `exasol connect -c "CREATE SCHEMA DEMO"`. To import as another database user, pass
`--username` and `--password`.

With `--append`, the file's rows are added to an existing table, and the table is created if it
does not exist; `--append` cannot be combined with `--replace`. When appending to an existing
table, columns are matched by position, not by name: the file must have the same number of columns
as the table, in the same order, otherwise values land in the wrong column when the types fit.
Column names, and so `--upper-case-columns`, play no part there. Running the same append again adds
the rows again, so check the table before retrying. Appending to an existing table needs only the
`IMPORT` privilege and the right to insert into the table.

Except when appending to an existing table, the command imports the file the same way as the SQL
statement below, so the same staging table, privileges and, by default, column naming apply. The
file path contains only ASCII letters, digits, spaces and `: < > / . _ - ~`, and on Windows also
`\`, so administrative shares such as `\\server\C$` are not supported. If a folder name contains
other characters, run the command from that folder and pass only the file name; if the file name
does, rename or copy the file.

### Import with SQL

`exasol connect` also creates a table from a local Parquet file:

```sql
CREATE OR REPLACE TABLE DEMO.SALES AS (
    IMPORT FROM LOCAL PARQUET FILE '/path/to/sales.parquet'
);
```

Run the statement through `exasol connect -c` or place it in a file passed to `exasol connect -f`.
Columns keep the names from the Parquet file, so quote lowercase names in queries, for example
`SELECT "order_id" FROM DEMO.SALES`. Without `OR REPLACE`, the statement fails if the table
already exists. The file is first imported into a temporary `PARQUET_IMPORT_...` table in the same
schema, so a failed import leaves an existing table unchanged. To load a file into an existing
table, use `IMPORT INTO <table> FROM LOCAL PARQUET FILE '<path>'`.

The statement has these limitations:

- The table name includes a schema. Quoted names keep their case and spaces, but the schema
  name contains only letters, digits and underscores, even when quoted.
- The path contains only ASCII letters, digits, spaces and `: < > / . _ - ~`, so on Windows
  separate folders with `/`.
- Column sizes can differ from those Exasol infers for the same file in object storage. For
  example, text columns may be created as `VARCHAR(2000000)`.
- Other statements, such as `CREATE TABLE ... AS SELECT ... FROM (IMPORT FROM LOCAL PARQUET ...)`,
  are rejected.
- You need the `IMPORT` and `CREATE TABLE` system privileges. In a schema you do not own, you also
  need to create, insert into, select from and drop tables there, for example through the
  `CREATE ANY TABLE`, `INSERT ANY TABLE`, `SELECT ANY TABLE` and `DROP ANY TABLE` privileges.

See [Load data](https://docs.exasol.com/db/latest/loading_data.htm) for the other supported import
methods.
