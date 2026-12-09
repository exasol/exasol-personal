# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Launcher tests for node details and node access that presets publish.

The presets reach their node through a local Python script, so no cloud
resources or local runtime are involved.
"""

import json
import subprocess
import sys
from pathlib import Path
from typing import Any, Final

import pytest

from .helpers import run_command

pytestmark = pytest.mark.openspec("node-access")

FIXTURES_DIR: Final = (
    Path(__file__).resolve().parents[1] / "fixtures" / "presets" / "node-access"
)
COMMAND_NODE: Final = FIXTURES_DIR / "command-node"
NODE_READER: Final = FIXTURES_DIR / "node-reader"

# Stands in for the executable that reaches the node: it records the
# arguments it receives, one JSON list per line.
ACCESS_SCRIPT: Final = """\
import json
import sys
from pathlib import Path

with (Path(__file__).parent / "calls.jsonl").open("a", encoding="utf-8") as calls:
    calls.write(json.dumps(sys.argv[1:]) + "\\n")
"""


class CommandNode:
    """A deployment whose node n11 is reached through the access script."""

    def __init__(self, exasol_path: str, tmp_path: Path) -> None:
        self.exasol_path = exasol_path
        self.script = tmp_path / "access.py"
        self.script.write_text(ACCESS_SCRIPT)
        self.deployment_dir = tmp_path / "deployment"

    def install(
        self, *extra_presets: Path, mode: str = "full"
    ) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [
                self.exasol_path,
                "install",
                str(COMMAND_NODE),
                *(str(preset) for preset in extra_presets),
                *self.dir_flag,
                "--no-launcher-version-check",
                "--access-executable",
                sys.executable,
                "--access-script",
                str(self.script),
                "--mode",
                mode,
            ],
            capture_output=True,
            text=True,
            encoding="utf-8",
            check=False,
        )

    @property
    def dir_flag(self) -> list[str]:
        return ["--deployment-dir", str(self.deployment_dir)]

    def run(self, *args: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [self.exasol_path, *self.dir_flag, *args],
            capture_output=True,
            text=True,
            encoding="utf-8",
            stdin=subprocess.DEVNULL,
            check=False,
        )

    def calls(self) -> list[list[str]]:
        calls_file = self.script.parent / "calls.jsonl"
        if not calls_file.exists():
            return []
        return [json.loads(line) for line in calls_file.read_text().splitlines()]

    def nodes(self) -> dict[str, Any]:
        info = run_command([self.exasol_path, "info", "--json", *self.dir_flag]).stdout
        nodes: dict[str, Any] = json.loads(info)["deployment"]["nodes"]
        return nodes


@pytest.fixture
def command_node(exasol_path: str, tmp_path: Path) -> CommandNode:
    return CommandNode(exasol_path, tmp_path)


def test_info_reports_published_node_endpoint(command_node: CommandNode) -> None:
    # Given a deployment whose preset publishes node n11 with a host and port
    installed = command_node.install()
    assert installed.returncode == 0, installed.stderr

    # When the deployment details are queried
    nodes = command_node.nodes()

    # Then n11 is reported with its endpoint
    assert nodes["n11"]["publicIp"] == "127.0.0.1"
    assert nodes["n11"]["database"]["dbPort"] == "8563"


def test_later_preset_reads_node_published_earlier(command_node: CommandNode) -> None:
    # Given a preset that copies node n11 into node n12 after n11 is published
    # When both presets are deployed in that order
    installed = command_node.install(NODE_READER)

    # Then the later preset read the details of n11
    assert installed.returncode == 0, installed.stderr
    n12 = command_node.nodes()["n12"]
    assert n12["publicIp"] == "127.0.0.1"
    assert n12["database"]["dbPort"] == "8563"


def test_node_with_port_and_no_host_fails_deploy(command_node: CommandNode) -> None:
    # Given a preset that publishes node n11 with a database port and no host
    # When the deployment is installed
    installed = command_node.install(mode="no-host")

    # Then it fails naming the node and the missing host
    assert installed.returncode != 0
    assert 'node "n11"' in installed.stderr
    assert "needs a host" in installed.stderr


def test_unknown_access_kind_fails_deploy(command_node: CommandNode) -> None:
    # Given a preset that publishes access of kind telnet
    # When the deployment is installed
    installed = command_node.install(mode="unknown-kind")

    # Then it fails naming the kind
    assert installed.returncode != 0
    assert 'unknown access kind "telnet"' in installed.stderr


def test_host_shell_command_runs_through_command_access(
    command_node: CommandNode,
) -> None:
    # Given a node that publishes command access
    installed = command_node.install()
    assert installed.returncode == 0, installed.stderr

    # When a command is run in a host shell
    result = command_node.run("shell", "host", "--", "uname", "-a")

    # Then the executable ran with the command arguments followed by the command
    assert result.returncode == 0, result.stderr
    assert command_node.calls()[-1] == ["exec", "uname", "-a"]


def test_host_shell_fails_for_node_without_access(command_node: CommandNode) -> None:
    # Given a node that publishes no access
    installed = command_node.install(mode="no-access")
    assert installed.returncode == 0, installed.stderr

    # When a host shell is opened on it
    result = command_node.run("shell", "host", "--node", "n11")

    # Then it fails naming the node and its missing shell access
    assert result.returncode != 0
    assert 'node "n11" has no shell access' in result.stderr


def test_container_shell_runs_published_command_interactively(
    command_node: CommandNode,
) -> None:
    # Given a preset that publishes a container command for node n11
    installed = command_node.install()
    assert installed.returncode == 0, installed.stderr

    # When a container shell is opened
    result = command_node.run("shell", "container")

    # Then the command ran on n11 with the terminal arguments of its access
    assert result.returncode == 0, result.stderr
    assert command_node.calls()[-1] == ["exec-tty", "container-shell"]


def test_container_shell_fails_without_published_command(
    command_node: CommandNode,
) -> None:
    # Given a deployment in which no preset publishes a container command
    installed = command_node.install(mode="no-container")
    assert installed.returncode == 0, installed.stderr

    # When a container shell is opened
    result = command_node.run("shell", "container")

    # Then it fails stating that the deployment has no container shell
    assert result.returncode != 0
    assert "this deployment has no container shell" in result.stderr


def test_install_function_runs_node_command_through_command_access(
    command_node: CommandNode,
) -> None:
    # Given a node of the deployment that publishes command access
    # When the preset's install function runs a command on that node
    installed = command_node.install()

    # Then the command ran through the node's access
    assert installed.returncode == 0, installed.stderr
    assert command_node.calls() == [["exec", "install-step"]]
