# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

import json
import os
import subprocess
import time
from pathlib import Path
from typing import Final

import pytest

from .helpers import (
    container_engine_args,
    deployments_root,
    env_with_home,
    first_preset_id_or_skip,
    record_running_local_deployment,
    run_command,
)

DEFAULT_STATUS_TIMEOUT_SECONDS: Final = 5
UNRESPONSIVE_DEPLOYMENT_COUNT: Final = 3


def test_deployments_list_json_is_empty_array_when_none_exist(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a fresh home directory with no deployments
    home = tmp_path / "home"
    home.mkdir()
    launcher = str(Path(exasol_path).resolve())

    # When deployments list is invoked
    result = subprocess.run(
        [launcher, "deployments", "list", "--json"],
        env=env_with_home(home),
        capture_output=True,
        text=True,
        check=True,
    )

    # Then it succeeds with an empty JSON array, not null
    assert json.loads(result.stdout) == []


def _kept_legacy_deployment(home: Path, name: str) -> Path:
    path = home / ".exasol" / "personal" / "deployments" / name
    path.mkdir(parents=True)
    (path / ".dirmutex.shared.1").touch()
    return path


@pytest.mark.openspec("deployment-directory-listing")
def test_deployments_list_includes_kept_legacy_default(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a default deployment kept at the legacy root
    home = tmp_path / "home"
    legacy_dir = _kept_legacy_deployment(home, "default")

    # When managed deployments are listed
    result = subprocess.run(
        [str(Path(exasol_path).resolve()), "deployments", "list", "--json"],
        env=env_with_home(home),
        capture_output=True,
        text=True,
        check=True,
    )

    # Then the default entry uses the legacy path
    entries = json.loads(result.stdout)
    assert [(entry["name"], entry["path"]) for entry in entries] == [
        ("default", str(legacy_dir))
    ]


@pytest.mark.openspec("deployment-directory-listing")
def test_deployments_list_includes_kept_legacy_named_deployment(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a named deployment kept at the legacy root and one at the new root
    home = tmp_path / "home"
    legacy_dir = _kept_legacy_deployment(home, "alpha")
    new_dir = deployments_root(home) / "zeta"
    new_dir.mkdir(parents=True)

    # When managed deployments are listed
    result = subprocess.run(
        [str(Path(exasol_path).resolve()), "deployments", "list", "--json"],
        env=env_with_home(home),
        capture_output=True,
        text=True,
        check=True,
    )

    # Then both entries appear in name order with their selected paths
    entries = json.loads(result.stdout)
    assert [(entry["name"], entry["path"]) for entry in entries] == [
        ("alpha", str(legacy_dir)),
        ("zeta", str(new_dir)),
    ]


@pytest.mark.openspec("deployment-directory-listing")
def test_deployments_list_prefers_new_path_on_name_collision(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given paths with the same name at both managed roots
    home = tmp_path / "home"
    legacy_dir = _kept_legacy_deployment(home, "shared")
    new_dir = deployments_root(home) / "shared"
    new_dir.mkdir(parents=True)

    # When managed deployments are listed
    result = subprocess.run(
        [str(Path(exasol_path).resolve()), "deployments", "list", "--json"],
        env=env_with_home(home),
        capture_output=True,
        text=True,
        check=True,
    )

    # Then one entry uses the new path and the kept legacy path still exists
    entries = json.loads(result.stdout)
    assert [(entry["name"], entry["path"]) for entry in entries] == [
        ("shared", str(new_dir))
    ]
    assert legacy_dir.is_dir()


def test_deployments_list_reports_named_deployments(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given two named deployments, one initialized and one not
    home = tmp_path / "home"
    home.mkdir()
    infra_id = first_preset_id_or_skip(exasol_path)
    launcher = str(Path(exasol_path).resolve())
    run_command(
        [
            launcher,
            "init",
            infra_id,
            "--deployment",
            "staging",
            "--no-launcher-version-check",
        ],
        env=env_with_home(home),
    )
    (deployments_root(home) / "empty-named").mkdir(parents=True)

    # When deployments list is invoked with --json
    result = subprocess.run(
        [launcher, "deployments", "list", "--json"],
        env=env_with_home(home),
        capture_output=True,
        text=True,
        check=True,
    )

    # Then it reports both entries, sorted alphabetically, with correct status
    entries = json.loads(result.stdout)
    names = [entry["name"] for entry in entries]
    assert names == sorted(names)
    assert "staging" in names
    assert "empty-named" in names

    staging = next(entry for entry in entries if entry["name"] == "staging")
    assert staging["status"] == "initialized"
    assert staging["presets"][0] == infra_id

    empty_named = next(entry for entry in entries if entry["name"] == "empty-named")
    assert empty_named["status"] == "not_initialized"
    assert "presets" not in empty_named


def _set_workflow_state(
    deployment_dir: Path, workflow_state: dict[str, object]
) -> None:
    launcher_state_path = deployment_dir / ".exasolLauncherState.json"
    state = json.loads(launcher_state_path.read_text())
    state["currentWorkflowState"] = workflow_state
    launcher_state_path.write_text(json.dumps(state))


def test_deployments_list_reports_same_status_as_status_command(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a named deployment whose persisted workflow state is running
    home = tmp_path / "home"
    home.mkdir()
    infra_id = first_preset_id_or_skip(exasol_path)
    launcher = str(Path(exasol_path).resolve())
    named_dir = deployments_root(home) / "staging"
    run_command(
        [
            launcher,
            "init",
            infra_id,
            "--deployment",
            "staging",
            "--no-launcher-version-check",
        ],
        env=env_with_home(home),
    )
    _set_workflow_state(named_dir, {"running": {}})
    status_result = subprocess.run(
        [launcher, "status", "--deployment", "staging", "--json"],
        env=env_with_home(home),
        capture_output=True,
        text=True,
        check=True,
    )

    # When deployments list is invoked with --json
    result = subprocess.run(
        [launcher, "deployments", "list", "--json"],
        env=env_with_home(home),
        capture_output=True,
        text=True,
        check=True,
    )

    # Then the entry reports the canonical status and keeps its preset identity
    entries = json.loads(result.stdout)
    staging = next(entry for entry in entries if entry["name"] == "staging")
    assert staging["status"] == json.loads(status_result.stdout)["status"]
    assert staging["presets"][0] == infra_id
    assert "active" not in staging


@pytest.mark.openspec("deployment-directory-listing", "deployment-status-timeout")
@pytest.mark.skipif(os.name == "nt", reason="uses a POSIX fake Podman executable")
def test_deployments_list_bounds_status_checks_and_runs_them_concurrently(
    exasol_path: str,
    tmp_path: Path,
    unresponsive_db_port: int,
    hanging_podman_env: dict[str, str],
) -> None:
    # Given several named deployments whose runtime and database never answer
    home = tmp_path / "home"
    home.mkdir()
    env = {**env_with_home(home), "PATH": hanging_podman_env["PATH"]}
    launcher = str(Path(exasol_path).resolve())
    names = [f"hung-{index}" for index in range(UNRESPONSIVE_DEPLOYMENT_COUNT)]
    for name in names:
        run_command(
            [
                launcher,
                "init",
                "local",
                *container_engine_args("podman"),
                "--deployment",
                name,
                "--no-launcher-version-check",
            ],
            env=env,
        )
        record_running_local_deployment(
            deployments_root(home) / name,
            unresponsive_db_port,
        )

    # When deployments list is invoked
    started = time.monotonic()
    result = subprocess.run(
        [launcher, "deployments", "list", "--json"],
        env=env,
        capture_output=True,
        text=True,
        check=True,
        timeout=120,
    )
    elapsed = time.monotonic() - started

    # Then every deployment is reported, and the whole call waits about one
    # status bound rather than one bound per deployment
    entries = json.loads(result.stdout)
    assert sorted(entry["name"] for entry in entries) == names
    assert all(entry["status"] for entry in entries)
    assert elapsed >= DEFAULT_STATUS_TIMEOUT_SECONDS - 1
    assert elapsed < 2 * DEFAULT_STATUS_TIMEOUT_SECONDS


def test_deployments_list_does_not_accept_deployment_dir_or_deployment(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a fresh home directory
    home = tmp_path / "home"
    home.mkdir()
    launcher = str(Path(exasol_path).resolve())

    # When deployments list is invoked with --deployment-dir or --deployment
    dir_result = subprocess.run(
        [launcher, "deployments", "list", "--deployment-dir", str(tmp_path)],
        env=env_with_home(home),
        capture_output=True,
        text=True,
        check=False,
    )
    deployment_result = subprocess.run(
        [launcher, "deployments", "list", "--deployment", "staging"],
        env=env_with_home(home),
        capture_output=True,
        text=True,
        check=False,
    )

    # Then both are rejected as unknown flags
    assert dir_result.returncode != 0
    assert "unknown flag" in dir_result.stderr
    assert deployment_result.returncode != 0
    assert "unknown flag" in deployment_result.stderr


@pytest.mark.openspec("deployment-directory-listing")
def test_deployments_list_leaves_state_files_unchanged(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a named deployment whose persisted state is running
    home = tmp_path / "home"
    home.mkdir()
    launcher = str(Path(exasol_path).resolve())
    run_command(
        [
            launcher,
            "init",
            first_preset_id_or_skip(exasol_path),
            "--deployment",
            "staging",
            "--no-launcher-version-check",
        ],
        env=env_with_home(home),
    )
    state_path = deployments_root(home) / "staging" / ".exasolLauncherState.json"
    _set_workflow_state(state_path.parent, {"running": {}})
    before = state_path.read_bytes()

    # When deployments list is invoked
    run_command([launcher, "deployments", "list", "--json"], env=env_with_home(home))

    # Then the state file keeps its content
    assert state_path.read_bytes() == before
