# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

import json
import os
from pathlib import Path
from subprocess import CalledProcessError
from typing import Final

import pytest

from .helpers import first_preset_id_or_skip, preset_id_or_skip, run_command

BUILT_IN_PRESETS: Final = {
    "aws",
    "azure",
    "exoscale",
    "ionos",
    "local",
    "stackit",
    "ubuntu",
}


def test_presets_help_mentions_subcommands(exasol_path: str) -> None:
    # When I call `exasol presets --help`
    result = run_command([exasol_path, "presets", "--help"])
    output: str = result.stdout

    # Then I see that this command group exists and offers basic functionality
    assert "presets" in output.lower()
    assert "list" in output.lower()
    assert "export" in output.lower()


def test_presets_list_outputs_sections(exasol_path: str) -> None:
    # When I call `exasol presets list`
    result = run_command([exasol_path, "presets", "list"])
    output: str = result.stdout

    # Then I see the preset list and the compatibility matrix
    assert "Presets:" in output
    assert "Compatibility matrix" in output


def test_presets_list_json_is_valid(exasol_path: str) -> None:
    # When I call `exasol presets list --json`
    result = run_command([exasol_path, "presets", "list", "--json"])

    # Then the output is parseable JSON with the expected top-level key
    data = json.loads(result.stdout)
    assert isinstance(data, dict)
    assert isinstance(data["presets"], list)


def test_presets_export_writes_files(exasol_path: str, tmp_path: Path) -> None:
    # Given an empty target directory
    preset_id = first_preset_id_or_skip(exasol_path)
    target = tmp_path / "export"
    target.mkdir()

    # When `exasol presets export` is called for that preset
    result = run_command(
        [exasol_path, "presets", "export", preset_id, "--to", str(target)]
    )

    # Then it succeeds and writes the preset with its manifest
    assert result.returncode == 0
    assert (target / "preset.yaml").exists()


def test_presets_export_fails_on_non_empty_dir(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a non-empty target directory
    preset_id = first_preset_id_or_skip(exasol_path)
    target = tmp_path / "non_empty"
    target.mkdir()
    (target / "somefile.txt").write_text("x")

    # When `exasol presets export` is called
    args = [
        exasol_path,
        "presets",
        "export",
        preset_id,
        "--to",
        str(target),
    ]
    with pytest.raises(CalledProcessError) as exc:
        run_command(args)

    # Then it fails
    assert exc.value.returncode != 0
    assert "not empty" in exc.value.stderr.lower()


def _env_without_launcher_cache(tmp_path: Path) -> dict[str, str]:
    empty = tmp_path / "empty-user-dirs"
    empty.mkdir()
    env = os.environ.copy()
    for variable in ("HOME", "USERPROFILE", "XDG_CACHE_HOME", "LOCALAPPDATA"):
        env[variable] = str(empty)

    return env


def test_presets_list_reports_all_built_in_presets_without_cache(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a launcher with no resource cache
    env = _env_without_launcher_cache(tmp_path)

    # When the presets are listed as text and as JSON
    text = run_command([exasol_path, "presets", "list"], env=env).stdout
    catalog = json.loads(
        run_command([exasol_path, "presets", "list", "--json"], env=env).stdout
    )

    # Then every built-in preset is listed in both forms
    listed_in_text = {
        line.split(" - ", maxsplit=1)[0].strip()
        for line in text.split("Compatibility matrix")[0].splitlines()
        if " - " in line
    }
    listed_in_json = {preset["id"] for preset in catalog["presets"]}
    assert listed_in_text >= BUILT_IN_PRESETS
    assert listed_in_json == listed_in_text


def test_presets_export_writes_nested_directories(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given an embedded preset whose templates live in nested directories
    preset_id = preset_id_or_skip(exasol_path, "aws")
    target = tmp_path / "export"
    target.mkdir()

    # When it is exported
    run_command(
        [
            exasol_path,
            "presets",
            "export",
            preset_id,
            "--to",
            str(target),
        ]
    )

    # Then files below nested directories are written, not only top-level ones
    nested_files = [
        path
        for path in target.rglob("*")
        if path.is_file() and len(path.relative_to(target).parts) > 2  # noqa: PLR2004
    ]
    assert nested_files
