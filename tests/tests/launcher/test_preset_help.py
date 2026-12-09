# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Launcher tests for the help that describes the presets a command selects."""

import re
from pathlib import Path

import pytest

from .helpers import compatible_preset_pair_or_skip, run_command

pytestmark = pytest.mark.openspec("preset-contextual-help")

VERSION_VARIABLE = (
    "variables:\n  version:\n    description: Version\n"
    "    type: string\n    default: '0'\n"
)


def _preset(root: Path, name: str, manifest: str = "") -> str:
    directory = root / name
    directory.mkdir()
    (directory / "preset.yaml").write_text(
        f"name: {name}\ndescription: Describes {name}\n{manifest}"
    )

    return str(directory)


def _help(exasol_path: str, *presets: str) -> str:
    return run_command([exasol_path, "install", *presets, "--help"]).stdout


def _described_presets(output: str) -> list[str]:
    return re.findall(r"Preset `([^`]+)`:", output)


def test_help_describes_every_selected_preset_in_order(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given three presets
    presets = [_preset(tmp_path, name) for name in ("a", "b", "c")]

    # When help is invoked for them
    output = _help(exasol_path, *presets)

    # Then each is identified and described in the given order
    descriptions = [output.index(f"Describes {name}") for name in ("a", "b", "c")]
    assert _described_presets(output) == presets
    assert descriptions == sorted(descriptions)


def test_help_prefixes_colliding_parameters_with_preset_name(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given two presets that declare a variable with the same name
    first = _preset(tmp_path, "first", VERSION_VARIABLE)
    second = _preset(tmp_path, "second", VERSION_VARIABLE)

    # When help is invoked for both
    output = _help(exasol_path, first, second)

    # Then each parameter is shown under its prefixed flag
    assert "--first.version" in output
    assert "--second.version" in output


def test_help_names_compatible_presets(exasol_path: str) -> None:
    # Given a preset that satisfies the requirements of another built-in preset
    provider, requirer = compatible_preset_pair_or_skip(exasol_path)

    # When help is invoked for it
    output = _help(exasol_path, provider)

    # Then the compatible preset is named
    compatible = re.search(r"Compatible presets: (.+)", output)
    assert compatible
    assert requirer in compatible.group(1).split(", ")


def test_help_reports_no_compatible_preset(exasol_path: str, tmp_path: Path) -> None:
    # Given a preset that provides nothing
    preset = _preset(tmp_path, "alone")

    # When help is invoked for it
    output = _help(exasol_path, preset)

    # Then the help reports that no preset is compatible
    assert "Compatible presets: none" in output


def test_help_describes_only_the_selected_preset(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a preset
    preset = _preset(tmp_path, "only")

    # When help is invoked for it
    output = _help(exasol_path, preset)

    # Then it is the only preset described
    assert _described_presets(output) == [preset]
    assert "Available presets:" not in output


def test_help_describes_only_the_two_selected_presets(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given two presets
    presets = [_preset(tmp_path, name) for name in ("a", "b")]

    # When help is invoked for both
    output = _help(exasol_path, *presets)

    # Then they are the only presets described
    assert _described_presets(output) == presets
    assert "Available presets:" not in output


def test_usage_and_example_name_the_selected_preset(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a preset
    preset = _preset(tmp_path, "selected")

    # When help is invoked for it
    output = _help(exasol_path, preset)

    # Then the usage line and an example start with that preset
    assert f"exasol install {preset} [preset name-or-path]..." in output
    assert f"  exasol install {preset}\n" in output


def test_example_pairs_selected_preset_with_compatible_preset(
    exasol_path: str,
) -> None:
    # Given a preset that satisfies the requirements of another built-in preset
    provider, _ = compatible_preset_pair_or_skip(exasol_path)

    # When help is invoked for it
    output = _help(exasol_path, provider)

    # Then an example follows the selected preset with a compatible preset
    compatible = re.search(r"Compatible presets: (.+)", output)
    assert compatible
    assert any(
        f"  exasol install {provider} {name}" in output
        for name in compatible.group(1).split(", ")
    )


def test_usage_and_example_name_every_selected_preset_in_order(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given two presets
    first, second = (_preset(tmp_path, name) for name in ("a", "b"))

    # When help is invoked for both
    output = _help(exasol_path, first, second)

    # Then the usage line and an example name both in the given order
    assert f"exasol install {first} {second} [preset name-or-path]..." in output
    assert f"  exasol install {first} {second}\n" in output
