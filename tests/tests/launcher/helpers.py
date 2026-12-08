# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Helper utilities for launcher tests."""

import json
import os
import subprocess
import sys
from pathlib import Path
from subprocess import CompletedProcess
from typing import Any

import pytest


def container_engine_args(engine: str) -> list[str]:
    """Return init flags that pin a local deployment's container engine.

    Tests that fake an engine must pin it, or `auto` selects a real installed engine.
    macOS offers no choice, so it gets no flag.
    """
    if sys.platform == "darwin":
        return []
    return ["--container-engine", engine]


def launcher_home_overrides(home: Path) -> dict[str, str]:
    """Environment overrides that move every launcher-owned location into home.

    The launcher resolves its deployments, configuration, and cache locations
    from platform-specific variables, so overriding the home variables alone
    would leave a command reading and writing the real user's configuration
    and cache directories. Keep these in sync with run() in
    user-docs/scripts/cli_reference.py.
    """
    return {
        "HOME": str(home),
        "USERPROFILE": str(home),
        "HOMEDRIVE": "",
        "HOMEPATH": "",
        "XDG_CONFIG_HOME": str(home / ".config"),
        "XDG_CACHE_HOME": str(home / ".cache"),
        "APPDATA": str(home / "AppData" / "Roaming"),
        "LOCALAPPDATA": str(home / "AppData" / "Local"),
    }


def env_with_home(home: Path) -> dict[str, str]:
    """Build a full environment whose launcher-owned locations live inside home."""
    env = os.environ.copy()
    env.update(launcher_home_overrides(home))
    return env


FAKE_ENGINE_EXIT_CODE = 97


def fake_container_engines(
    directory: Path, podman_script: str | None = None
) -> dict[str, str]:
    """Return a PATH override whose podman and docker are fakes in directory.

    A launcher test that reaches a real container engine can start a real
    database container that outlives the test. Every fake without a script
    records its arguments in directory / "engine-calls", reports the call on
    stderr, and fails at once. podman_script replaces the body of the POSIX
    fake podman, for tests that need it to behave differently.
    """
    directory.mkdir(parents=True, exist_ok=True)
    calls = directory / "engine-calls"
    for engine in ("podman", "docker"):
        if sys.platform == "win32":
            if podman_script is not None:
                msg = "custom fake engines need a POSIX shell"
                raise NotImplementedError(msg)
            (directory / f"{engine}.cmd").write_text(
                "@echo off\r\n"
                f'echo {engine} %*>>"{calls}"\r\n'
                f"echo fake container engine called: {engine} %* 1>&2\r\n"
                f"exit /b {FAKE_ENGINE_EXIT_CODE}\r\n"
            )
            continue
        body = (
            f"echo \"{engine} $*\" >> '{calls}'\n"
            f'echo "fake container engine called: {engine} $*" >&2\n'
            f"exit {FAKE_ENGINE_EXIT_CODE}"
        )
        if engine == "podman" and podman_script is not None:
            body = podman_script
        script = directory / engine
        script.write_text(f"#!/bin/sh\n{body}\n")
        script.chmod(0o700)
    return {"PATH": f"{directory}{os.pathsep}{os.environ['PATH']}"}


def env_without_container_engines(home: Path) -> dict[str, str]:
    """Like env_with_home, with container engines that fail at once.

    See fake_container_engines.
    """
    return env_with_home(home) | fake_container_engines(
        home / ".fake-container-engines"
    )


def deployments_root(home: Path) -> Path:
    """Where the launcher keeps managed deployments below an isolated home."""
    if sys.platform == "win32":
        return home / "AppData" / "Local" / "exasol" / "launcher" / "deployments"
    return home / ".exasol" / "launcher" / "deployments"


def run_command(
    command: list[str], env: dict[str, str] | None = None
) -> CompletedProcess[str]:
    """Run CLI commands in launcher tests.

    Output is captured, so an unexpected failure would otherwise report only an
    exit code. The captured streams are attached as exception notes, which
    pytest prints with the traceback, so the launcher's own error is visible
    without re-running the command by hand.
    """
    try:
        return subprocess.run(
            command,
            capture_output=True,
            text=True,
            # The launcher writes UTF-8 on every platform, including the Unicode
            # box drawing in rendered tables. Without this, Windows decodes with
            # the locale code page and a table crashes the reader thread, which
            # surfaces as an empty stdout rather than a decode error.
            encoding="utf-8",
            check=True,
            env=env if env is not None else os.environ.copy(),
        )
    except subprocess.CalledProcessError as error:
        error.add_note(f"command: {' '.join(command)}")
        error.add_note(f"stdout:\n{error.stdout or '<empty>'}")
        error.add_note(f"stderr:\n{error.stderr or '<empty>'}")
        raise


def first_preset_id_or_skip(exasol_path: str, preset_type: str) -> str:
    """Return the first embedded preset ID for a given type, or skip if none exist."""
    result = run_command([exasol_path, "presets", "list", "--json"])
    data = json.loads(result.stdout)
    presets_list = data.get(preset_type)
    if not isinstance(presets_list, list) or len(presets_list) == 0:
        pytest.skip(f"no presets found for type {preset_type!r}")

    first_preset: dict[str, Any] = next(iter(presets_list), {})
    preset_id = first_preset.get("id")
    if not isinstance(preset_id, str) or preset_id.strip() == "":
        pytest.skip(f"first preset in type {preset_type!r} has no id")

    return preset_id


def first_infrastructure_preset_id_or_skip(exasol_path: str) -> str:
    return first_preset_id_or_skip(exasol_path, "infrastructures")


def first_installation_preset_id_or_skip(exasol_path: str) -> str:
    return first_preset_id_or_skip(exasol_path, "installations")


def preset_id_or_skip(exasol_path: str, preset_type: str, preset_id: str) -> str:
    """Return an embedded preset ID if present, or skip."""
    result = run_command([exasol_path, "presets", "list", "--json"])
    data = json.loads(result.stdout)
    presets_list = data.get(preset_type)
    if not isinstance(presets_list, list):
        pytest.skip(f"no presets found for type {preset_type!r}")

    for preset in presets_list:
        if preset.get("id") == preset_id:
            return preset_id

    pytest.skip(f"preset {preset_id!r} not found for type {preset_type!r}")


def installation_preset_id_or_skip(exasol_path: str, preset_id: str) -> str:
    return preset_id_or_skip(exasol_path, "installations", preset_id)


def preset_description_or_skip(
    exasol_path: str, preset_type: str, preset_id: str
) -> str:
    """Return an embedded preset's description as reported by the preset listing."""
    result = run_command([exasol_path, "presets", "list", "--json"])
    data = json.loads(result.stdout)
    presets_list = data.get(preset_type)
    if not isinstance(presets_list, list):
        pytest.skip(f"no presets found for type {preset_type!r}")

    for preset in presets_list:
        if preset.get("id") != preset_id:
            continue
        description = preset.get("description")
        if isinstance(description, str) and description.strip() != "":
            return description
        pytest.skip(f"preset {preset_id!r} reports no description")

    pytest.skip(f"preset {preset_id!r} not found for type {preset_type!r}")


def compatible_preset_pair_or_skip(exasol_path: str) -> tuple[str, str]:
    """Return a preset pair the generic compatibility matrix reports as compatible.

    The pair is read from the generic help's matrix rather than from preset-specific
    help, so a test asserting preset-specific output does not source its own input
    from the output it verifies.
    """
    result = run_command([exasol_path, "install", "--help"])
    lines = result.stdout.splitlines()
    for index, line in enumerate(lines):
        if "Compatibility matrix" not in line:
            continue
        installation_ids = lines[index + 1].split()[1:]
        for row in lines[index + 2 :]:
            cells = row.split()
            if len(cells) != len(installation_ids) + 1:
                break
            for installation_id, cell in zip(installation_ids, cells[1:], strict=True):
                if cell == "yes":
                    return cells[0], installation_id

    pytest.skip("the compatibility matrix reports no compatible preset pair")


def export_preset(
    exasol_path: str, preset_id: str, preset_type: str, to_dir: str
) -> None:
    """Export a preset to a directory (used to test preset path argument variants)."""
    run_command(
        [
            exasol_path,
            "presets",
            "export",
            preset_id,
            "--type",
            preset_type,
            "--to",
            to_dir,
        ]
    )


def record_running_local_deployment(deployment_dir: Path, db_port: int) -> None:
    """Mark an initialized local deployment as running on the given database port."""
    launcher_state_path = deployment_dir / ".exasolLauncherState.json"
    state = json.loads(launcher_state_path.read_text())
    state["currentWorkflowState"] = {"running": {}}
    launcher_state_path.write_text(json.dumps(state))
    (deployment_dir / "deployment.json").write_text(
        json.dumps(
            {
                "backend": "local",
                "deploymentId": deployment_dir.name,
                "deploymentState": "running",
                "connection": {
                    "host": "127.0.0.1",
                    "dbPort": db_port,
                    "insecureSkipCertValidation": True,
                },
            }
        )
    )
    (deployment_dir / "secrets.json").write_text(json.dumps({"dbPassword": "exasol"}))
