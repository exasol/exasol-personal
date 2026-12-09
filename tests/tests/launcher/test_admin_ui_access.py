# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Launcher tests for the Admin UI metadata of nodes that presets publish."""

import json
from pathlib import Path
from typing import Any

import pytest

from .helpers import run_command

pytestmark = pytest.mark.openspec("admin-ui-access")

PRESET_SCRIPT = """\
load("@launcher", "deployment")

def deploy(ctx):
    deployment.set_secrets(dbPassword = "unused")
    deployment.set_node("n11", publicIp = "127.0.0.1", database = {database})
"""


def _deploy_published_node(
    exasol_path: str, tmp_path: Path, database: dict[str, str]
) -> dict[str, Any]:
    preset = tmp_path / "preset"
    preset.mkdir()
    (preset / "preset.yaml").write_text("name: preset\ndescription: Publishes n11\n")
    (preset / "preset.star").write_text(
        PRESET_SCRIPT.format(database=json.dumps(database))
    )
    deployment_dir = tmp_path / "deployment"
    flags = ["--deployment-dir", str(deployment_dir)]
    run_command(
        [exasol_path, "init", str(preset), *flags, "--no-launcher-version-check"]
    )
    run_command([exasol_path, "deploy", *flags])

    info: dict[str, Any] = json.loads((deployment_dir / "deployment.json").read_text())

    return info


def test_deployment_json_contains_admin_ui_of_published_node(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a preset whose node publishes the Admin UI port and URL
    database = {"dbPort": "8563", "uiPort": "8443", "url": "https://127.0.0.1:8443"}

    # When the deployment is deployed
    info = _deploy_published_node(exasol_path, tmp_path, database)

    # Then deployment.json carries the Admin UI URL
    assert info["connection"]["adminUi"]["url"] == "https://127.0.0.1:8443"


def test_deployment_json_omits_admin_ui_when_node_publishes_none(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a preset whose node publishes only the database port
    database = {"dbPort": "8563"}

    # When the deployment is deployed
    info = _deploy_published_node(exasol_path, tmp_path, database)

    # Then deployment.json has no Admin UI connection object
    assert "adminUi" not in info["connection"]
