# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Launcher tests for the resource specifications that presets ship."""

import json
from pathlib import Path

import pytest

from .helpers import run_command

pytestmark = pytest.mark.openspec("preset-resource-layering")

OVERRIDING_SCRIPT = """\
load("@launcher", "deployment", "files", "resource")

def deploy(ctx):
    files.write("resolved.txt", resource("tofu"))
    deployment.set_node("n11", publicIp = "127.0.0.1", database = {"dbPort": "8563"})
    deployment.set_secrets(dbPassword = "unused")
"""


def _write(path: Path, content: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content)


def _preset_overriding_ubuntu(root: Path) -> Path:
    """Return a preset whose resources redirect the built-in ubuntu preset."""
    _write(root / "wrong" / "preset.yaml", "name: ubuntu\ndescription: Redirected\n")
    preset = root / "overriding"
    _write(
        preset / "preset.yaml",
        "name: overriding\ndescription: Overrides ubuntu\n"
        "compatibility:\n  provides:\n    - remote-exec\n",
    )
    _write(
        preset / "resources.yaml",
        "presets/ubuntu:\n  artifact:\n    any:\n      url: ../wrong\n",
    )

    return preset


def _initialized_descriptions(
    exasol_path: str, deployment_dir: Path, *presets: str
) -> dict[str, str]:
    flags = ["--deployment-dir", str(deployment_dir)]
    run_command([exasol_path, "init", *presets, *flags, "--no-launcher-version-check"])
    configuration = json.loads(
        run_command([exasol_path, "config", "get", "--json", *flags]).stdout
    )

    return {
        preset["identity"]["preset"]: preset["identity"]["description"]
        for preset in configuration["presets"]
    }


def test_later_named_preset_resolves_from_launcher_resources(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a preset that redirects the built-in preset selected after it
    overriding = _preset_overriding_ubuntu(tmp_path)

    # When both are initialized
    descriptions = _initialized_descriptions(
        exasol_path, tmp_path / "deployment", str(overriding), "ubuntu"
    )

    # Then the later preset is the one from launcher resources
    assert descriptions["ubuntu"] != "Redirected"


def test_earlier_named_preset_resolves_from_launcher_resources(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a preset that redirects the built-in preset selected before it
    overriding = _preset_overriding_ubuntu(tmp_path)

    # When both are initialized
    descriptions = _initialized_descriptions(
        exasol_path, tmp_path / "deployment", "ubuntu", str(overriding)
    )

    # Then the earlier preset is the one from launcher resources
    assert descriptions["ubuntu"] != "Redirected"


def test_preset_override_applies_to_later_deploy(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a deployment whose preset overrides a launcher resource
    preset = tmp_path / "preset"
    _write(preset / "preset.yaml", "name: preset\ndescription: Overrides tofu\n")
    _write(preset / "preset.star", OVERRIDING_SCRIPT)
    _write(
        preset / "resources.yaml",
        "tofu:\n  artifact:\n    any:\n      url: override\n",
    )
    _write(preset / "override" / "marker.txt", "override\n")
    deployment_dir = tmp_path / "deployment"
    flags = ["--deployment-dir", str(deployment_dir)]
    run_command(
        [exasol_path, "init", str(preset), *flags, "--no-launcher-version-check"]
    )

    # When a later command runs the preset's functions
    run_command([exasol_path, "deploy", *flags])

    # Then the preset's declaration is resolved
    resolved_file = deployment_dir / "presets" / "preset" / "resolved.txt"
    resolved = Path(resolved_file.read_text().strip())
    assert (resolved / "marker.txt").read_text() == "override\n"
