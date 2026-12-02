# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Offline import CLI: argument validation and pre-deploy error handling."""

import subprocess
from pathlib import Path

import pytest

from .helpers import first_infrastructure_preset_id_or_skip, run_command

pytestmark = pytest.mark.openspec("local-parquet-import")


def _initialized_deployment(exasol_path: str, tmp_path: Path) -> Path:
    deployment_dir = tmp_path / "deployment"
    deployment_dir.mkdir()
    run_command(
        [
            exasol_path,
            "init",
            first_infrastructure_preset_id_or_skip(exasol_path),
            "--deployment-dir",
            str(deployment_dir),
            "--no-launcher-version-check",
        ]
    )
    return deployment_dir


def _run_import(
    exasol_path: str, deployment_dir: Path, *args: str
) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [exasol_path, "import", *args, "--deployment-dir", str(deployment_dir)],
        capture_output=True,
        text=True,
        check=False,
    )


def test_help_describes_table_and_path_rules(exasol_path: str) -> None:
    # When the import help is rendered
    proc = run_command([exasol_path, "import", "--help"])

    # Then it documents the table form, replace, append and the path characters
    assert "<schema>.<table>" in proc.stdout
    assert "--replace" in proc.stdout
    assert "--append" in proc.stdout
    assert "double quotes" in proc.stdout
    assert ": < > / . _ - ~" in proc.stdout


def test_table_flag_is_required(exasol_path: str, tmp_path: Path) -> None:
    # Given an initialized deployment directory
    deployment_dir = _initialized_deployment(exasol_path, tmp_path)

    # When import runs without --table
    proc = _run_import(exasol_path, deployment_dir, "sales.parquet")

    # Then it names the missing flag
    assert proc.returncode != 0
    assert "--table is required" in proc.stderr


def test_append_and_replace_are_exclusive(exasol_path: str, tmp_path: Path) -> None:
    # Given an initialized deployment directory
    deployment_dir = _initialized_deployment(exasol_path, tmp_path)

    # When import runs with both --append and --replace
    proc = _run_import(
        exasol_path,
        deployment_dir,
        "sales.parquet",
        "--table",
        "DEMO.SALES",
        "--append",
        "--replace",
    )

    # Then it fails naming both flags
    assert proc.returncode != 0
    assert "append" in proc.stderr
    assert "replace" in proc.stderr


def test_file_argument_is_required(exasol_path: str, tmp_path: Path) -> None:
    # Given an initialized deployment directory
    deployment_dir = _initialized_deployment(exasol_path, tmp_path)

    # When import runs without a file
    proc = _run_import(exasol_path, deployment_dir, "--table", "DEMO.SALES")

    # Then it reports the missing argument
    assert proc.returncode != 0
    assert "accepts 1 arg(s), received 0" in proc.stderr


def test_table_without_schema_shows_qualified_form(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given an initialized deployment directory
    deployment_dir = _initialized_deployment(exasol_path, tmp_path)

    # When the table name has no schema
    proc = _run_import(exasol_path, deployment_dir, "sales.parquet", "--table", "SALES")

    # Then the error shows the qualified form
    assert proc.returncode != 0
    assert "needs a schema, use <schema>.<table>" in proc.stderr


@pytest.mark.parametrize("table", ["DEMO.", "A.B.C", 'DEMO."open', "DEMO.SALES;"])
def test_malformed_table_name_is_rejected(
    exasol_path: str, tmp_path: Path, table: str
) -> None:
    # Given an initialized deployment directory
    deployment_dir = _initialized_deployment(exasol_path, tmp_path)

    # When the table name is malformed
    proc = _run_import(exasol_path, deployment_dir, "sales.parquet", "--table", table)

    # Then the error names the supported form
    assert proc.returncode != 0
    assert "invalid table name" in proc.stderr
    assert "use <schema>.<table>" in proc.stderr


def test_import_without_deployment_explains_state(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given an initialized deployment directory that was never deployed
    deployment_dir = _initialized_deployment(exasol_path, tmp_path)

    # When import runs with a valid table name
    proc = _run_import(
        exasol_path, deployment_dir, "sales.parquet", "--table", "DEMO.SALES"
    )

    # Then it fails with the same deployment-state error as connect, without a panic
    connect = subprocess.run(
        [exasol_path, "connect", "--deployment-dir", str(deployment_dir)],
        capture_output=True,
        text=True,
        check=False,
    )
    assert proc.returncode != 0
    assert "panic:" not in proc.stderr.lower()
    assert proc.stderr.splitlines()[-1] == connect.stderr.splitlines()[-1]
