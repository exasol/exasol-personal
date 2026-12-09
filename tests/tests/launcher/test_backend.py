# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Preset compatibility behavior (offline)."""

from pathlib import Path
from subprocess import CalledProcessError

import pytest

from tests.testcase_helpers import run_command


def test_compatible_pair_succeeds(exasol_path: str, tmp_path: Path) -> None:
    # Given an empty deployment directory
    deployment_dir = tmp_path / "deployment"
    deployment_dir.mkdir()

    # When a compatible preset pair is initialized
    result = run_command(
        [
            exasol_path,
            "init",
            "aws",
            "ubuntu",
            "--deployment-dir",
            str(deployment_dir),
            "--no-launcher-version-check",
        ]
    )

    # Then it succeeds
    assert result.returncode == 0


@pytest.mark.openspec("preset-composition")
def test_incompatible_pair_rejected_before_mutation(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given an empty deployment directory
    deployment_dir = tmp_path / "deployment"
    deployment_dir.mkdir()

    # When presets are initialized whose requirements are not met
    command = [
        exasol_path,
        "init",
        "local",
        "ubuntu",
        "--deployment-dir",
        str(deployment_dir),
        "--no-launcher-version-check",
    ]
    with pytest.raises(CalledProcessError) as exc:
        run_command(command)

    # Then it fails naming the preset and the unmet requirement and writes nothing
    stderr = exc.value.stderr or ""
    assert 'preset "ubuntu" requires "remote-exec"' in stderr
    assert list(deployment_dir.iterdir()) == []


@pytest.mark.parametrize(
    "command",
    [["presets", "list"], ["init", "--help"]],
    ids=["presets-list", "init-help"],
)
def test_compatibility_matrix_rendered(exasol_path: str, command: list[str]) -> None:
    # When the command output is rendered
    output = run_command([exasol_path, *command]).stdout

    # Then it contains the compatibility matrix with yes/no cells
    assert "Compatibility matrix" in output
    assert "yes" in output
    assert "no" in output


PRESET_FLAGS = ("--cluster-size", "--instance-type")


def test_help_subcommand_matches_help_flag(exasol_path: str) -> None:
    # When preset help is rendered both ways
    via_help = run_command([exasol_path, "help", "init", "aws"]).stdout
    via_flag = run_command([exasol_path, "init", "aws", "--help"]).stdout

    # Then both surface the same preset-specific flags
    for flag in PRESET_FLAGS:
        assert flag in via_help
        assert flag in via_flag
