## 1. Import command

- [x] 1.1 Expose table creation from a local Parquet file on the database connection, with a schema check and a typed existing-table error, keeping the `exasol connect` path and messages unchanged; add unit tests.
- [x] 1.2 Add `exasol import` with `--table` parsing, `--replace`, connection flags, Windows separator conversion and `--json` output; add unit, launcher and live tests.
- [x] 1.3 Describe the command in the user documentation, regenerate the CLI reference and add a `CHANGELOG.md` entry.
- [x] 1.4 Add `--upper-case-columns` to `exasol import`, passing the driver's upper-case column naming through the import; add unit and live tests, and update the documentation, CLI reference and changelog entry.
