# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

import csv
import json
import shutil
import subprocess
import uuid
from collections.abc import Iterator
from pathlib import Path
from typing import Final

import pytest

from framework.deployment import Deployment

pytestmark = pytest.mark.openspec("local-parquet-import")

_PARQUET_FIXTURE: Final = (
    Path(__file__).parent / "assets" / "local_parquet_fixture.parquet"
)
_FIXTURE_NAMES: Final = [["alpha"], ["beta"], ["gamma"]]


def _parquet_file(directory: Path, name: str = "sales.parquet") -> Path:
    directory.mkdir(parents=True, exist_ok=True)
    path = directory / name
    shutil.copy(_PARQUET_FIXTURE, path)
    return path


def _csv_rows(deployment: Deployment, query: str) -> list[list[str]]:
    proc = deployment.connect("--csv", "--command", query, capture_output=True)
    return list(csv.reader(proc.stdout.splitlines()))[1:]


def _import_error(deployment: Deployment, *args: str) -> str:
    with pytest.raises(subprocess.CalledProcessError) as error_info:
        deployment.import_file(*args, capture_output=True)
    return str(error_info.value.stderr or "")


@pytest.fixture
def schema(reusable_live_deployment: Deployment) -> Iterator[str]:
    name = f"IMPORT_CMD_{uuid.uuid4().hex[:8].upper()}"
    reusable_live_deployment.connect(
        "--command", f"CREATE SCHEMA {name};", capture_output=True
    )
    yield name
    reusable_live_deployment.connect(
        "--command", f"DROP SCHEMA IF EXISTS {name} CASCADE;", capture_output=True
    )


def test_import_creates_table_with_inferred_columns(
    reusable_live_deployment: Deployment, schema: str, tmp_path: Path
) -> None:
    """The command creates a filled table from a native path on every platform."""
    # Given a local Parquet file addressed with the platform's own separators
    path = _parquet_file(tmp_path / "client_only")

    # When it is imported with an unquoted table name
    proc = reusable_live_deployment.import_file(
        str(path), "--table", f"{schema.lower()}.parquet_rows", capture_output=True
    )

    # Then the table is upper-cased, has the file's columns and contains its rows
    assert f"Imported 3 rows into {schema}.PARQUET_ROWS." in proc.stdout
    assert _csv_rows(
        reusable_live_deployment,
        "SELECT COLUMN_NAME, COLUMN_TYPE FROM SYS.EXA_ALL_COLUMNS "  # noqa: S608 - test-generated identifier
        f"WHERE COLUMN_SCHEMA = '{schema}' AND COLUMN_TABLE = 'PARQUET_ROWS' "
        "ORDER BY COLUMN_ORDINAL_POSITION;",
    ) == [["id", "DECIMAL(19,0)"], ["name", "VARCHAR(2000000) UTF8"]]
    assert (
        _csv_rows(
            reusable_live_deployment,
            f'SELECT "name" FROM {schema}.PARQUET_ROWS ORDER BY "id";',  # noqa: S608 - test-generated identifier
        )
        == _FIXTURE_NAMES
    )


def test_import_upper_cases_columns_on_request(
    reusable_live_deployment: Deployment, schema: str, tmp_path: Path
) -> None:
    """--upper-case-columns creates upper-case columns queried without quotes."""
    # Given a local Parquet file with lower-case column names
    path = _parquet_file(tmp_path)

    # When it is imported with --upper-case-columns
    reusable_live_deployment.import_file(
        str(path), "--table", f"{schema}.T", "--upper-case-columns", capture_output=True
    )

    # Then the columns are upper-cased and can be queried without quotes
    assert _csv_rows(
        reusable_live_deployment,
        "SELECT COLUMN_NAME FROM SYS.EXA_ALL_COLUMNS "  # noqa: S608 - test-generated identifier
        f"WHERE COLUMN_SCHEMA = '{schema}' AND COLUMN_TABLE = 'T' "
        "ORDER BY COLUMN_ORDINAL_POSITION;",
    ) == [["ID"], ["NAME"]]
    assert (
        _csv_rows(
            reusable_live_deployment,
            f"SELECT name FROM {schema}.T ORDER BY id;",  # noqa: S608 - test-generated identifier
        )
        == _FIXTURE_NAMES
    )


def test_import_keeps_quoted_table_name_and_reports_json(
    reusable_live_deployment: Deployment, schema: str, tmp_path: Path
) -> None:
    """A double-quoted table name keeps its spelling and --json reports the result."""
    # Given a local Parquet file
    path = _parquet_file(tmp_path)

    # When it is imported into a quoted table name with JSON output
    proc = reusable_live_deployment.import_file(
        str(path), "--table", f'{schema}."Sales 2024"', "--json", capture_output=True
    )

    # Then stdout is one JSON document and the table has exactly the quoted name
    assert json.loads(proc.stdout) == {
        "schema": schema,
        "table": "Sales 2024",
        "rowsImported": 3,
    }
    assert (
        _csv_rows(
            reusable_live_deployment,
            f'SELECT "name" FROM {schema}."Sales 2024" ORDER BY "id";',  # noqa: S608 - test-generated identifier
        )
        == _FIXTURE_NAMES
    )


def test_import_into_quoted_lower_case_schema(
    reusable_live_deployment: Deployment, tmp_path: Path
) -> None:
    """A double-quoted schema name keeps its lower-case spelling."""
    # Given a schema created with a quoted lower-case name
    path = _parquet_file(tmp_path)
    schema = f"import_cmd_{uuid.uuid4().hex[:8]}"
    reusable_live_deployment.connect(
        "--command", f'CREATE SCHEMA "{schema}";', capture_output=True
    )
    try:
        # When a file is imported into it with the quoted name
        proc = reusable_live_deployment.import_file(
            str(path), "--table", f'"{schema}".T', capture_output=True
        )

        # Then the table is created in that schema and contains the file's rows
        assert f'Imported 3 rows into "{schema}".T.' in proc.stdout
        assert (
            _csv_rows(
                reusable_live_deployment,
                f'SELECT "name" FROM "{schema}".T ORDER BY "id";',  # noqa: S608 - test-generated identifier
            )
            == _FIXTURE_NAMES
        )
    finally:
        reusable_live_deployment.connect(
            "--command",
            f'DROP SCHEMA IF EXISTS "{schema}" CASCADE;',
            capture_output=True,
        )


def test_import_replace_replaces_existing_table(
    reusable_live_deployment: Deployment, schema: str, tmp_path: Path
) -> None:
    """--replace replaces an existing table with the file's columns and rows."""
    # Given an existing table with other columns and rows
    path = _parquet_file(tmp_path)
    reusable_live_deployment.connect(
        "--command",
        f"CREATE TABLE {schema}.T (old_column VARCHAR(10)); "  # noqa: S608 - test-generated identifier
        f"INSERT INTO {schema}.T VALUES ('stale');",
        capture_output=True,
    )

    # When the file is imported with --replace
    reusable_live_deployment.import_file(
        str(path), "--table", f"{schema}.T", "--replace", capture_output=True
    )

    # Then the table holds only the file's rows
    assert (
        _csv_rows(
            reusable_live_deployment,
            f'SELECT "name" FROM {schema}.T ORDER BY "id";',  # noqa: S608 - test-generated identifier
        )
        == _FIXTURE_NAMES
    )


def test_import_without_replace_keeps_existing_table(
    reusable_live_deployment: Deployment, schema: str, tmp_path: Path
) -> None:
    """Without --replace an existing table is kept and the error names --replace."""
    # Given an existing table
    path = _parquet_file(tmp_path)
    reusable_live_deployment.connect(
        "--command",
        f"CREATE TABLE {schema}.T (old_column VARCHAR(10)); "  # noqa: S608 - test-generated identifier
        f"INSERT INTO {schema}.T VALUES ('kept');",
        capture_output=True,
    )

    # When the file is imported without --replace
    error = _import_error(reusable_live_deployment, str(path), "--table", f"{schema}.T")

    # Then the error names --replace and the table keeps its rows
    assert f'table "{schema}"."T" already exists; use --replace' in error
    assert _csv_rows(
        reusable_live_deployment,
        f"SELECT old_column FROM {schema}.T;",  # noqa: S608 - test-generated identifier
    ) == [["kept"]]


def test_import_into_missing_schema_names_create_schema(
    reusable_live_deployment: Deployment, tmp_path: Path
) -> None:
    """A missing schema fails with the CREATE SCHEMA statement and is not created."""
    # Given a schema that does not exist
    path = _parquet_file(tmp_path)
    missing = f"IMPORT_MISSING_{uuid.uuid4().hex[:8].upper()}"

    # When a file is imported into it
    error = _import_error(
        reusable_live_deployment, str(path), "--table", f"{missing}.T"
    )

    # Then the error names the schema and the fix, and the schema still does not exist
    assert f'schema "{missing}" does not exist' in error
    assert f'CREATE SCHEMA "{missing}"' in error
    assert _csv_rows(
        reusable_live_deployment,
        "SELECT COUNT(*) FROM SYS.EXA_SCHEMAS "  # noqa: S608 - test-generated identifier
        f"WHERE SCHEMA_NAME = '{missing}';",
    ) == [["0"]]


def test_failed_import_keeps_existing_table(
    reusable_live_deployment: Deployment, schema: str, tmp_path: Path
) -> None:
    """A file that is not Parquet fails and leaves the existing table unchanged."""
    # Given an existing table and a file that is not Parquet
    not_parquet = tmp_path / "not_parquet.parquet"
    not_parquet.write_text("this is not a Parquet file\n")
    reusable_live_deployment.connect(
        "--command",
        f"CREATE TABLE {schema}.T (old_column VARCHAR(10)); "  # noqa: S608 - test-generated identifier
        f"INSERT INTO {schema}.T VALUES ('kept');",
        capture_output=True,
    )

    # When the file is imported with --replace
    _import_error(
        reusable_live_deployment,
        str(not_parquet),
        "--table",
        f"{schema}.T",
        "--replace",
    )

    # Then only the original table remains, with its rows
    assert _csv_rows(
        reusable_live_deployment,
        "SELECT TABLE_NAME FROM SYS.EXA_ALL_TABLES "  # noqa: S608 - test-generated identifier
        f"WHERE TABLE_SCHEMA = '{schema}';",
    ) == [["T"]]
    assert _csv_rows(
        reusable_live_deployment,
        f"SELECT old_column FROM {schema}.T;",  # noqa: S608 - test-generated identifier
    ) == [["kept"]]


def test_import_as_user_with_create_table_privilege(
    reusable_live_deployment: Deployment, tmp_path: Path
) -> None:
    """A user who owns a schema imports into it with only CREATE TABLE."""
    # Given a user with CREATE TABLE who owns a schema
    path = _parquet_file(tmp_path)
    suffix = uuid.uuid4().hex[:8].upper()
    schema = f"IMPORT_OWNED_{suffix}"
    user = f"IMPORT_USER_{suffix}"
    password = f"Import{suffix}"
    try:
        reusable_live_deployment.connect(
            "--command",
            f'CREATE USER {user} IDENTIFIED BY "{password}"; '
            f"GRANT CREATE SESSION, CREATE TABLE, IMPORT TO {user}; "
            f"CREATE SCHEMA {schema}; ALTER SCHEMA {schema} CHANGE OWNER {user};",
            capture_output=True,
        )

        # When the user creates and then replaces a table
        for extra in ([], ["--replace"]):
            reusable_live_deployment.import_file(
                str(path),
                "--table",
                f"{schema}.T",
                "-u",
                user,
                "-p",
                password,
                *extra,
                capture_output=True,
            )

        # Then the table contains the file's rows
        assert (
            _csv_rows(
                reusable_live_deployment,
                f'SELECT "name" FROM {schema}.T ORDER BY "id";',  # noqa: S608 - test-generated identifier
            )
            == _FIXTURE_NAMES
        )
    finally:
        reusable_live_deployment.connect(
            "--command",
            f"DROP SCHEMA IF EXISTS {schema} CASCADE; DROP USER IF EXISTS {user};",
            capture_output=True,
        )


def test_import_rejects_unsupported_path_characters(
    shared_live_deployment: Deployment, tmp_path: Path
) -> None:
    """A file name with unsupported characters fails with the supported ones named."""
    # Given a file whose name contains parentheses
    path = _parquet_file(tmp_path, "sales (1).parquet")

    # When it is imported
    error = _import_error(shared_live_deployment, str(path), "--table", "S.T")

    # Then the error names the supported characters
    assert "may only contain ASCII letters" in error


def test_import_relative_path_avoids_folder_restrictions(
    reusable_live_deployment: Deployment, schema: str, tmp_path: Path
) -> None:
    """Run from a folder with unsupported characters, a relative file name imports."""
    # Given a file in a folder whose name contains parentheses
    folder = tmp_path / "exports (2024)"
    _parquet_file(folder)

    # When the command runs from that folder with only the file name
    launcher = reusable_live_deployment.launcher.launcher_path
    subprocess.run(
        [
            str(Path(shutil.which(launcher) or launcher).resolve()),
            "import",
            "sales.parquet",
            "--table",
            f"{schema}.T",
            "--deployment-dir",
            reusable_live_deployment.deployment_dir.name,
        ],
        cwd=folder,
        capture_output=True,
        text=True,
        check=True,
    )

    # Then the table contains the file's rows
    assert (
        _csv_rows(
            reusable_live_deployment,
            f'SELECT "name" FROM {schema}.T ORDER BY "id";',  # noqa: S608 - test-generated identifier
        )
        == _FIXTURE_NAMES
    )
