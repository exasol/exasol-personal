# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Coordination of concurrent launcher commands on one deployment (offline).

A fake Podman that never completes keeps a launcher command running while it
holds the deployment: `exasol deploy` and `exasol stop` change it, `exasol diag
local` reads it. Every other launcher command gets container engines that fail
at once, so no test reaches a real one.
"""

import contextlib
import json
import os
import signal
import subprocess
import sys
import time
from collections.abc import Iterator
from pathlib import Path
from typing import Final

import pytest

from .helpers import (
    container_engine_args,
    deployments_root,
    env_without_container_engines,
    fake_container_engines,
    record_running_local_deployment,
    run_command,
)

pytestmark = [
    pytest.mark.openspec("launcher-locking"),
    pytest.mark.skipif(
        sys.platform.startswith("win"),
        reason="uses a POSIX fake Podman executable and POSIX signals",
    ),
]

# The launcher on macOS runs local deployments in its virtual machine, never
# through the fake Podman that holds a deployment in these tests.
holds_a_deployment = pytest.mark.skipif(
    not sys.platform.startswith("linux"),
    reason="uses a POSIX fake Podman that only Linux local deployments call",
)

HOLDER_START_TIMEOUT_SECONDS: Final = 60
STATUS_TIMEOUT_SECONDS: Final = "2"
LAUNCHER_STATE_FILE: Final = ".exasolLauncherState.json"
OLDER_VERSION_MARKER: Final = ".dirmutex.exclusive"


@pytest.fixture
def home(tmp_path: Path) -> Path:
    path = tmp_path / "home"
    path.mkdir()
    return path


def _init(exasol_path: str, home: Path, *selection: str) -> None:
    run_command(
        [
            exasol_path,
            "init",
            "local",
            *container_engine_args("podman"),
            *selection,
            "--no-launcher-version-check",
        ],
        env=env_without_container_engines(home),
    )


@pytest.fixture
def initialized_dir(exasol_path: str, tmp_path: Path, home: Path) -> Path:
    """Return an initialized local deployment."""
    path = tmp_path / "initialized"
    _init(exasol_path, home, "--deployment-dir", str(path))
    return path


@pytest.fixture
def deployment_dir(exasol_path: str, tmp_path: Path, home: Path) -> Path:
    """Return an initialized local deployment recorded as running."""
    path = tmp_path / "deployment"
    _init(exasol_path, home, "--deployment-dir", str(path))
    record_running_local_deployment(path, db_port=1)
    return path


def _launcher(
    exasol_path: str, home: Path, *args: str, env: dict[str, str] | None = None
) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [exasol_path, *args],
        capture_output=True,
        text=True,
        encoding="utf-8",
        check=False,
        timeout=120,
        env=env if env is not None else env_without_container_engines(home),
    )


@contextlib.contextmanager
def _holding_command(
    exasol_path: str, tmp_path: Path, home: Path, *args: str
) -> Iterator[subprocess.Popen[bytes]]:
    """Run a launcher command that hangs in Podman while it uses the deployment."""
    started = tmp_path / "podman-started"
    started.unlink(missing_ok=True)
    env = env_without_container_engines(home) | fake_container_engines(
        tmp_path / "hanging-podman-bin",
        podman_script=f"touch '{started}'\nexec sleep 600",
    )
    process = subprocess.Popen(
        [exasol_path, *args],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        env=env,
        start_new_session=True,
    )
    try:
        deadline = time.monotonic() + HOLDER_START_TIMEOUT_SECONDS
        while not started.exists():
            if process.poll() is not None:
                pytest.fail(f"{args} exited with {process.returncode} before Podman")
            if time.monotonic() > deadline:
                pytest.fail(f"{args} did not reach Podman")
            time.sleep(0.1)
        yield process
    finally:
        with contextlib.suppress(ProcessLookupError):
            os.killpg(process.pid, signal.SIGKILL)
        process.wait()


def _status(exasol_path: str, home: Path, deployment_dir: Path) -> dict[str, str]:
    result = _launcher(
        exasol_path,
        home,
        "status",
        "--json",
        "--timeout",
        STATUS_TIMEOUT_SECONDS,
        "--deployment-dir",
        str(deployment_dir),
    )
    assert result.returncode == 0, result.stderr
    status: dict[str, str] = json.loads(result.stdout)
    return status


def _remove(
    exasol_path: str, home: Path, deployment_dir: Path
) -> subprocess.CompletedProcess[str]:
    return _launcher(
        exasol_path,
        home,
        "remove",
        "--auto-approve",
        "--deployment-dir",
        str(deployment_dir),
    )


def _deploying(
    exasol_path: str, tmp_path: Path, home: Path, deployment_dir: Path
) -> contextlib.AbstractContextManager[subprocess.Popen[bytes]]:
    return _holding_command(
        exasol_path, tmp_path, home, "deploy", "--deployment-dir", str(deployment_dir)
    )


@holds_a_deployment
def test_concurrent_changing_commands_exclude_each_other(
    exasol_path: str, tmp_path: Path, home: Path, initialized_dir: Path
) -> None:
    # Given a deploy that is still changing the deployment
    with _deploying(exasol_path, tmp_path, home, initialized_dir) as deploy:
        state_before = (initialized_dir / LAUNCHER_STATE_FILE).read_bytes()

        # When another command that changes the deployment starts
        result = _launcher(
            exasol_path, home, "deploy", "--deployment-dir", str(initialized_dir)
        )

        # Then it fails with an in-use error naming the deploy, without changes
        assert result.returncode != 0
        assert "is in use by `exasol deploy`" in result.stderr
        assert f"process {deploy.pid}" in result.stderr
        assert "Wait for it to finish or stop it" in result.stderr
        assert "Usage:" not in result.stderr
        assert (initialized_dir / LAUNCHER_STATE_FILE).read_bytes() == state_before


@holds_a_deployment
@pytest.mark.parametrize("command", ["stop", "start"])
def test_lifecycle_command_during_a_changing_command_is_skipped(
    exasol_path: str, tmp_path: Path, home: Path, initialized_dir: Path, command: str
) -> None:
    # Given a deploy that is still changing the deployment
    with _deploying(exasol_path, tmp_path, home, initialized_dir) as deploy:
        state_before = (initialized_dir / LAUNCHER_STATE_FILE).read_bytes()

        # When a lifecycle command runs on the same deployment
        result = _launcher(
            exasol_path,
            home,
            command,
            "--json",
            "--deployment-dir",
            str(initialized_dir),
        )

        # Then it warns that the deploy uses the deployment and succeeds
        # without changes or a result
        assert result.returncode == 0, result.stderr
        assert "is in use by `exasol deploy`" in result.stderr
        assert f"process {deploy.pid}" in result.stderr
        assert result.stdout == ""
        assert (initialized_dir / LAUNCHER_STATE_FILE).read_bytes() == state_before


@holds_a_deployment
def test_reading_commands_run_alongside_each_other(
    exasol_path: str, tmp_path: Path, home: Path, deployment_dir: Path
) -> None:
    # Given a diagnostic command that reads the deployment
    with _holding_command(
        exasol_path,
        tmp_path,
        home,
        "diag",
        "local",
        "--deployment-dir",
        str(deployment_dir),
    ):
        # When info runs on the same deployment
        result = _launcher(
            exasol_path, home, "info", "--json", "--deployment-dir", str(deployment_dir)
        )

        # Then it reports the deployment information
        assert result.returncode == 0, result.stderr
        assert json.loads(result.stdout)["deploymentDir"] == str(deployment_dir)


@holds_a_deployment
def test_status_reports_operation_in_progress_during_a_changing_command(
    exasol_path: str, tmp_path: Path, home: Path, deployment_dir: Path
) -> None:
    # Given a stop that is still changing the deployment
    with _holding_command(
        exasol_path, tmp_path, home, "stop", "--deployment-dir", str(deployment_dir)
    ):
        # When status runs on the same deployment
        status = _status(exasol_path, home, deployment_dir)

        # Then it reports an operation in progress by the stop
        assert status["status"] == "operation_in_progress"
        assert "`exasol stop`" in status["message"]


@holds_a_deployment
def test_info_reports_operation_in_progress_during_a_changing_command(
    exasol_path: str, tmp_path: Path, home: Path, initialized_dir: Path
) -> None:
    # Given a deploy that is still changing the deployment
    with _deploying(exasol_path, tmp_path, home, initialized_dir):
        # When info runs on the same deployment
        result = _launcher(
            exasol_path,
            home,
            "info",
            "--json",
            "--deployment-dir",
            str(initialized_dir),
        )

        # Then it reports an operation in progress as JSON
        assert result.returncode == 0, result.stderr
        assert json.loads(result.stdout) == {
            "deploymentDir": str(initialized_dir),
            "deploymentState": "operation_in_progress",
        }


@holds_a_deployment
def test_forcefully_terminated_launcher_leaves_the_deployment_usable(
    exasol_path: str, tmp_path: Path, home: Path, deployment_dir: Path
) -> None:
    # Given a stop that is changing the deployment
    with _holding_command(
        exasol_path, tmp_path, home, "stop", "--deployment-dir", str(deployment_dir)
    ) as stop:
        # When only the launcher is killed, leaving its Podman child running
        os.kill(stop.pid, signal.SIGKILL)
        stop.wait()

        # Then the next commands are not reported as in use
        assert _status(exasol_path, home, deployment_dir)["status"] != (
            "operation_in_progress"
        )
        result = _remove(exasol_path, home, deployment_dir)
        assert result.returncode == 0, result.stderr
        assert not deployment_dir.exists()


def test_older_version_lock_names_the_marker_and_unlock_command(
    exasol_path: str, home: Path, deployment_dir: Path
) -> None:
    # Given a lock that an older launcher version left in the deployment
    marker = deployment_dir / OLDER_VERSION_MARKER
    marker.touch()
    unlock = f"`exasol diag unlock --deployment-dir {deployment_dir}`"

    # When status and a changing command run on the deployment
    status = _status(exasol_path, home, deployment_dir)
    result = _remove(exasol_path, home, deployment_dir)

    # Then both name the lock file and the unlock command for the deployment
    assert status["status"] == "operation_in_progress"
    assert str(marker) in status["message"]
    assert unlock in status["message"]
    assert result.returncode != 0
    assert str(marker) in result.stderr
    assert unlock in result.stderr
    assert deployment_dir.exists()


def test_older_version_lock_on_a_named_deployment_names_its_unlock_command(
    exasol_path: str, home: Path
) -> None:
    # Given a lock that an older launcher version left on the deployment `dev`
    _init(exasol_path, home, "-d", "dev")
    marker = deployments_root(home) / "dev" / OLDER_VERSION_MARKER
    marker.touch()

    # When a changing command selects the deployment by name
    result = _launcher(exasol_path, home, "deploy", "-d", "dev")

    # Then it names the lock file and the unlock command for that name
    assert result.returncode != 0
    assert str(marker) in result.stderr
    assert "`exasol diag unlock -d dev`" in result.stderr


@pytest.mark.parametrize("command", ["init", "install"])
def test_failed_initialization_leaves_no_deployment_directory(
    exasol_path: str, tmp_path: Path, home: Path, command: str
) -> None:
    # Given a deployment directory that does not exist
    directory = tmp_path / "new"

    # When initialization fails on a misspelled preset
    result = _launcher(
        exasol_path,
        home,
        command,
        "locall",
        "--deployment-dir",
        str(directory),
        "--no-launcher-version-check",
    )

    # Then the directory still does not exist
    assert result.returncode != 0
    assert "locall" in result.stderr
    assert not directory.exists()


def test_status_on_an_empty_directory_leaves_it_empty(
    exasol_path: str, tmp_path: Path, home: Path
) -> None:
    # Given an existing empty directory that is not a deployment
    directory = tmp_path / "empty"
    directory.mkdir()

    # When status runs on it
    status = _status(exasol_path, home, directory)

    # Then it is reported as not initialized and stays empty
    assert status["status"] == "not_initialized"
    assert list(directory.iterdir()) == []


def test_remove_leaves_no_deployment_directory(
    exasol_path: str, home: Path, deployment_dir: Path
) -> None:
    # When the deployment is removed
    result = _remove(exasol_path, home, deployment_dir)

    # Then the deployment directory no longer exists
    assert result.returncode == 0, result.stderr
    assert not deployment_dir.exists()


def _diag_unlock(
    exasol_path: str, home: Path, deployment_dir: Path
) -> subprocess.CompletedProcess[str]:
    return _launcher(
        exasol_path, home, "diag", "unlock", "--deployment-dir", str(deployment_dir)
    )


def test_diag_unlock_clears_an_older_version_lock(
    exasol_path: str, home: Path, deployment_dir: Path
) -> None:
    # Given a lock that an older launcher version left in the deployment
    marker = deployment_dir / OLDER_VERSION_MARKER
    marker.touch()

    # When the lock is cleared
    result = _diag_unlock(exasol_path, home, deployment_dir)

    # Then the command reports the removal and the deployment is usable
    assert result.returncode == 0, result.stderr
    assert "Removed the deployment lock of an older launcher version" in result.stderr
    assert not marker.exists()
    assert _status(exasol_path, home, deployment_dir)["status"] != (
        "operation_in_progress"
    )


def test_diag_unlock_reports_that_there_was_no_lock(
    exasol_path: str, home: Path, deployment_dir: Path
) -> None:
    # When no older launcher version left a lock
    result = _diag_unlock(exasol_path, home, deployment_dir)

    # Then the command reports that there was nothing to remove
    assert result.returncode == 0, result.stderr
    assert "There was no deployment lock" in result.stderr


@holds_a_deployment
def test_diag_unlock_fails_while_this_version_uses_the_deployment(
    exasol_path: str, tmp_path: Path, home: Path, deployment_dir: Path
) -> None:
    # Given a command of this version that reads the deployment, and an
    # older version's lock
    marker = deployment_dir / OLDER_VERSION_MARKER
    with _holding_command(
        exasol_path,
        tmp_path,
        home,
        "diag",
        "local",
        "--deployment-dir",
        str(deployment_dir),
    ) as reader:
        marker.touch()

        # When the lock is cleared
        result = _diag_unlock(exasol_path, home, deployment_dir)

    # Then it fails with an in-use error naming that command
    assert result.returncode != 0
    assert "is in use by `exasol diag local`" in result.stderr
    assert f"process {reader.pid}" in result.stderr
    assert marker.exists()


@holds_a_deployment
def test_status_with_no_lock_runs_while_another_command_holds_the_deployment(
    exasol_path: str, tmp_path: Path, home: Path, initialized_dir: Path
) -> None:
    # Given a deploy that is still changing the deployment
    with _deploying(exasol_path, tmp_path, home, initialized_dir):
        # When status runs on the same deployment without locks
        result = _launcher(
            exasol_path,
            home,
            "status",
            "--json",
            "--no-lock",
            "--timeout",
            STATUS_TIMEOUT_SECONDS,
            "--deployment-dir",
            str(initialized_dir),
        )

        # Then it reports the status without an in-use error and warns
        # naming the option
        assert result.returncode == 0, result.stderr
        status = json.loads(result.stdout)
        assert status["deploymentDir"] == str(initialized_dir)
        assert "in use" not in status["message"] + result.stderr
        assert "--no-lock is set" in result.stderr
        assert "corrupt the deployment state" in result.stderr


@holds_a_deployment
def test_info_with_locking_disabled_through_the_environment(
    exasol_path: str, tmp_path: Path, home: Path, initialized_dir: Path
) -> None:
    # Given a deploy that is still changing the deployment, and locking
    # disabled through the environment
    env = env_without_container_engines(home) | {"EXASOL_LAUNCHER_NO_LOCK": "1"}
    with _deploying(exasol_path, tmp_path, home, initialized_dir):
        # When info runs with JSON output on the same deployment
        result = _launcher(
            exasol_path,
            home,
            "info",
            "--json",
            "--deployment-dir",
            str(initialized_dir),
            env=env,
        )

    # Then standard output contains only the JSON result and standard error
    # warns naming the variable
    assert result.returncode == 0, result.stderr
    report = json.loads(result.stdout)
    assert report["deploymentDir"] == str(initialized_dir)
    assert "presets" in report
    assert "EXASOL_LAUNCHER_NO_LOCK is set" in result.stderr
    assert result.stderr.count("Warning: EXASOL_LAUNCHER_NO_LOCK") == 1
