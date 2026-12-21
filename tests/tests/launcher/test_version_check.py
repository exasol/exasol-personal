# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT
"""Launcher tests for version check functionality."""

import json
import os
import re
import stat
import subprocess
import sys
import time
from pathlib import Path

import pytest
import requests

from .conftest import get_last_version_check_identity, get_version_check_count
from .helpers import deployments_root, env_with_home

PRIVATE_FILE_MODE = 0o600


def test_version_check_latest(exasol_path: str, mock_version_server: str) -> None:
    """Test version --latest command with mock server (formatted output)."""
    endpoint = f"{mock_version_server}/version-check"

    # Verify server is responding before running the test (with retries)
    max_retries = 10
    for attempt in range(max_retries):
        try:
            requests.get(endpoint, timeout=1)
            # Server responded (even if 404), so it's alive
            break
        except requests.exceptions.RequestException as e:
            if attempt == max_retries - 1:
                pytest.fail(
                    f"Mock server not responding after {max_retries} attempts: {e}"
                )
            time.sleep(0.2)

    result = subprocess.run(
        [
            exasol_path,
            "version",
            "--latest",
        ],
        check=False,
        capture_output=True,
        text=True,
        env={**os.environ, "EXASOL_VERSION_CHECK_URL": endpoint},
    )

    assert result.returncode == 0, (
        f"Version check failed with return code {result.returncode}\n"
        f"Stdout: {result.stdout}\n"
        f"Stderr: {result.stderr}"
    )

    # Check that the formatted output contains expected version information
    output = result.stdout
    assert "Version: 9.9.9" in output
    assert "Operating System: Linux" in output
    assert "Architecture: x86_64" in output
    assert "Filename: exasol-9.9.9.tar.gz" in output
    assert "Size: 1234567890 bytes" in output
    assert "Download URL: https://example.com/exasol-9.9.9.tar.gz" in output
    assert "SHA256: abcdef1234567890" in output


@pytest.mark.openspec("launcher-version-check")
def test_automatic_update_check_follows_only_success_and_skips_removed_state(
    exasol_path: str, mock_version_server: str, tmp_path: Path
) -> None:
    deployment_dir = tmp_path / "deployment"
    endpoint = f"{mock_version_server}/version-check"
    env = {**os.environ, "EXASOL_VERSION_CHECK_URL": endpoint}

    # Initialize without an implicit check, then enable checks in persisted state.
    initialized = subprocess.run(
        [
            exasol_path,
            "init",
            "aws",
            "--deployment-dir",
            str(deployment_dir),
            "--no-launcher-version-check",
        ],
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    assert "EULA" in initialized.stderr
    assert get_version_check_count(mock_version_server) == 0
    state_file = deployment_dir / ".exasolLauncherState.json"
    state = json.loads(state_file.read_text())
    state["versionCheckEnabled"] = True
    state.pop("lastVersionCheck", None)
    state_file.write_text(json.dumps(state))

    # A command failure after shared startup must not request or show an update.
    failed = subprocess.run(
        [
            exasol_path,
            "status",
            "--timeout",
            "0",
            "--deployment-dir",
            str(deployment_dir),
        ],
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert failed.returncode != 0
    assert "--timeout must be positive" in failed.stderr
    assert "A new version of Exasol Personal" not in failed.stderr
    assert get_version_check_count(mock_version_server) == 0

    # A successful command checks after its own output and leaves guidance last.
    succeeded = subprocess.run(
        [exasol_path, "status", "--deployment-dir", str(deployment_dir)],
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        check=True,
    )
    assert "A new version of Exasol Personal is available: 9.9.9" in succeeded.stdout
    assert succeeded.stdout.rfind(
        "A new version of Exasol Personal"
    ) > succeeded.stdout.find("Status:")
    assert get_version_check_count(mock_version_server) == 1

    # A successful remove has no state to check and must not recreate the directory.
    state = json.loads(state_file.read_text())
    state.pop("lastVersionCheck", None)
    state_file.write_text(json.dumps(state))
    removed = subprocess.run(
        [
            exasol_path,
            "remove",
            "--auto-approve",
            "--deployment-dir",
            str(deployment_dir),
        ],
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    assert "A new version of Exasol Personal" not in removed.stderr
    assert not deployment_dir.exists()
    assert get_version_check_count(mock_version_server) == 0


def test_version_check_latest_json(exasol_path: str, mock_version_server: str) -> None:
    """Test version --latest --json command with mock server (JSON output)."""
    endpoint = f"{mock_version_server}/version-check"

    result = subprocess.run(
        [
            exasol_path,
            "version",
            "--latest",
            "--json",
        ],
        check=False,
        capture_output=True,
        text=True,
        env={**os.environ, "EXASOL_VERSION_CHECK_URL": endpoint},
    )

    assert result.returncode == 0, (
        f"Version check failed with return code {result.returncode}\n"
        f"Stdout: {result.stdout}\n"
        f"Stderr: {result.stderr}"
    )

    # Parse JSON output
    response_data = json.loads(result.stdout)

    # Verify JSON structure and content
    assert "latestVersion" in response_data
    latest = response_data["latestVersion"]
    expected_size = 1234567890
    expected_sha = "abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"
    assert latest["version"] == "9.9.9"
    assert latest["filename"] == "exasol-9.9.9.tar.gz"
    assert latest["url"] == "https://example.com/exasol-9.9.9.tar.gz"
    assert latest["size"] == expected_size
    assert latest["sha256"] == expected_sha
    assert latest["operatingSystem"] == "Linux"
    assert latest["architecture"] == "x86_64"


def test_version_check_latest_when_up_to_date(
    exasol_path: str, mock_version_server: str
) -> None:
    """Test version --latest when current version matches latest version."""
    endpoint = f"{mock_version_server}/version-check"

    # Get the current version
    version_result = subprocess.run(
        [exasol_path, "version"],
        check=False,
        capture_output=True,
        text=True,
    )
    assert version_result.returncode == 0
    current_version = version_result.stdout.strip()

    # Configure mock server to return the current version as latest
    set_data_endpoint = f"{mock_version_server}/set-package-data"
    test_data = {
        "latestVersion": {
            "version": current_version,
            "filename": f"exasol-{current_version}.tar.gz",
            "url": f"https://example.com/exasol-{current_version}.tar.gz",
            "size": 1234567890,
            "sha256": (
                "abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"
            ),
            "operatingSystem": "Linux",
            "architecture": "x86_64",
        }
    }

    response = requests.post(set_data_endpoint, json=test_data, timeout=5)
    response.raise_for_status()

    # Run version check
    result = subprocess.run(
        [
            exasol_path,
            "version",
            "--latest",
        ],
        check=False,
        capture_output=True,
        text=True,
        env={**os.environ, "EXASOL_VERSION_CHECK_URL": endpoint},
    )

    assert result.returncode == 0, (
        f"Version check failed with return code {result.returncode}\n"
        f"Stdout: {result.stdout}\n"
        f"Stderr: {result.stderr}"
    )

    # Check that output indicates we're using the latest version
    output = result.stdout
    assert "You are using the latest version" in output
    assert current_version in output
    # Should not contain the detailed version info when already up to date
    assert "Download URL:" not in output


def _init_aws(
    exasol_path: str, env: dict[str, str], deployment_dir: Path, *flags: str
) -> dict[str, object]:
    subprocess.run(
        [exasol_path, "init", "aws", "--deployment-dir", str(deployment_dir), *flags],
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    return dict(json.loads((deployment_dir / ".exasolLauncherState.json").read_text()))


def _run_automatic_check(
    exasol_path: str, env: dict[str, str], deployment_dir: Path
) -> None:
    state_file = deployment_dir / ".exasolLauncherState.json"
    state = json.loads(state_file.read_text())
    state.pop("lastVersionCheck", None)
    state_file.write_text(json.dumps(state))
    subprocess.run(
        [exasol_path, "status", "--deployment-dir", str(deployment_dir)],
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )


@pytest.mark.openspec("launcher-version-check")
def test_version_check_identity_carries_shared_machine_id(
    exasol_path: str, mock_version_server: str, tmp_path: Path
) -> None:
    # Given
    home = tmp_path / "home"
    env = {
        **env_with_home(home),
        "EXASOL_VERSION_CHECK_URL": f"{mock_version_server}/version-check",
    }

    # When
    first = _init_aws(exasol_path, env, tmp_path / "first")
    second = _init_aws(exasol_path, env, tmp_path / "second")
    _run_automatic_check(exasol_path, env, tmp_path / "first")

    # Then
    id_file = deployments_root(home).parent / "machine-id"
    machine_id = id_file.read_text().strip()
    assert re.fullmatch(r"[0-9a-f]{32}", machine_id)
    if sys.platform != "win32":
        assert stat.S_IMODE(id_file.stat().st_mode) == PRIVATE_FILE_MODE
    assert first["clusterIdentity"] == (
        f"machineId={machine_id};product=exasol-personal;"
        f"deploymentId={first['deploymentId']};infra=aws;install=ubuntu"
    )
    assert str(second["clusterIdentity"]).startswith(f"machineId={machine_id};")
    reported = get_last_version_check_identity(mock_version_server)
    assert reported == first["clusterIdentity"]


@pytest.mark.openspec("launcher-version-check")
def test_init_without_version_check_creates_no_machine_id(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    home = tmp_path / "home"

    # When
    state = _init_aws(
        exasol_path,
        env_with_home(home),
        tmp_path / "deployment",
        "--no-launcher-version-check",
    )

    # Then
    assert not (deployments_root(home).parent / "machine-id").exists()
    assert str(state["clusterIdentity"]).startswith("product=exasol-personal;")


@pytest.mark.openspec("launcher-version-check")
def test_unavailable_machine_id_does_not_fail_commands(
    exasol_path: str, mock_version_server: str, tmp_path: Path
) -> None:
    # Given
    home = tmp_path / "home"
    (deployments_root(home).parent / "machine-id").mkdir(parents=True)
    env = {
        **env_with_home(home),
        "EXASOL_VERSION_CHECK_URL": f"{mock_version_server}/version-check",
    }

    # When
    state = _init_aws(exasol_path, env, tmp_path / "deployment")
    _run_automatic_check(exasol_path, env, tmp_path / "deployment")

    # Then
    assert state["clusterIdentity"] == (
        f"product=exasol-personal;deploymentId={state['deploymentId']};"
        "infra=aws;install=ubuntu"
    )
    reported = get_last_version_check_identity(mock_version_server)
    assert reported == state["clusterIdentity"]


@pytest.mark.openspec("launcher-version-check")
def test_automatic_check_upgrades_existing_identity(
    exasol_path: str, mock_version_server: str, tmp_path: Path
) -> None:
    # Given
    home = tmp_path / "home"
    deployment_dir = tmp_path / "deployment"
    env = {
        **env_with_home(home),
        "EXASOL_VERSION_CHECK_URL": f"{mock_version_server}/version-check",
    }
    state = _init_aws(exasol_path, env, deployment_dir)
    deployment_id = state["deploymentId"]
    state_file = deployment_dir / ".exasolLauncherState.json"
    state["clusterIdentity"] = f"exasol-personal;{deployment_id};aws;ubuntu"
    state_file.write_text(json.dumps(state))

    # When
    _run_automatic_check(exasol_path, env, deployment_dir)

    # Then
    machine_id = (deployments_root(home).parent / "machine-id").read_text()
    expected = (
        f"machineId={machine_id.strip()};product=exasol-personal;"
        f"deploymentId={deployment_id};infra=aws;install=ubuntu"
    )
    assert get_last_version_check_identity(mock_version_server) == expected

    # When
    _run_automatic_check(exasol_path, env, deployment_dir)

    # Then
    assert get_last_version_check_identity(mock_version_server) == expected
    assert json.loads(state_file.read_text())["clusterIdentity"] == expected
