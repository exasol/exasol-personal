# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

import contextlib
import json
import os
import shutil
import signal
import subprocess
import sys
import threading
import time
from collections.abc import Iterator
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Final

import pytest

from .helpers import (
    container_engine_args,
    deployments_root,
    env_with_home,
    env_without_container_engines,
    fake_container_engines,
    record_running_local_deployment,
    run_command,
)

CONCURRENT_DEPLOYMENT_COUNT: Final = 20
WAIT_TIMEOUT_SECONDS: Final = 60
WAITING_NOTICE: Final = "Waiting for another launcher to finish migrating"


def _seed_legacy_deployment(home: Path, name: str) -> Path:
    legacy_dir = home / ".exasol" / "personal" / "deployments" / name
    legacy_dir.mkdir(parents=True)
    (legacy_dir / "marker.txt").write_text("state")
    return legacy_dir


def _seed_kept_legacy_deployment(home: Path, name: str) -> Path:
    legacy_dir = _seed_legacy_deployment(home, name)
    (legacy_dir / ".dirmutex.shared.1").touch()
    return legacy_dir


def _legacy_history_path(home: Path) -> Path:
    if sys.platform == "win32":
        return home / "AppData" / "Local" / "exasol_history"
    if sys.platform == "darwin":
        return home / "Library" / "Caches" / "exasol_history"
    return home / ".cache" / "exasol_history"


def _run(
    exasol_path: str,
    home: Path,
    *args: str,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [str(Path(exasol_path).resolve()), *args],
        cwd=cwd,
        env=env if env is not None else env_with_home(home),
        capture_output=True,
        text=True,
        check=False,
    )


@pytest.mark.openspec("launcher-path-migration", "deployment-directory-resolution")
def test_command_runs_against_a_migrated_legacy_deployment(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a named deployment at the legacy location only
    home = tmp_path / "home"
    legacy_dir = _seed_legacy_deployment(home, "prod")

    # When a command selects that deployment by name
    result = _run(exasol_path, home, "status", "--json", "--deployment", "prod")

    # Then it is migrated first and the command resolves the new location
    assert result.returncode == 0, result.stderr
    new_dir = deployments_root(home) / "prod"
    assert f"Migrated managed deployments to {deployments_root(home)}" in result.stderr
    assert json.loads(result.stdout)["deploymentDir"] == str(new_dir)
    assert (new_dir / "marker.txt").read_text() == "state"
    assert not legacy_dir.exists()


@pytest.mark.openspec("deployment-directory-resolution")
def test_explicit_legacy_path_follows_the_migrated_deployment(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a named deployment at the legacy location only
    home = tmp_path / "home"
    legacy_dir = _seed_legacy_deployment(home, "prod")

    # When a command selects it by its legacy path
    result = _run(
        exasol_path, home, "status", "--json", "--deployment-dir", str(legacy_dir)
    )

    # Then it is migrated first and the command uses the new location
    assert result.returncode == 0, result.stderr
    new_dir = deployments_root(home) / "prod"
    assert f"Using migrated deployment directory: {new_dir}" in result.stderr
    assert json.loads(result.stdout)["deploymentDir"] == str(new_dir)
    assert not legacy_dir.exists()


@pytest.mark.openspec("deployment-directory-resolution")
def test_relative_legacy_path_follows_the_migrated_deployment(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a named deployment at the legacy location only
    home = tmp_path / "home"
    legacy_dir = _seed_legacy_deployment(home, "prod")

    # When a command selects it relative to the legacy deployments folder
    result = _run(
        exasol_path,
        home,
        "status",
        "--json",
        "--deployment-dir",
        "prod",
        cwd=legacy_dir.parent,
    )

    # Then it is migrated first and the command uses the new location
    assert result.returncode == 0, result.stderr
    new_dir = deployments_root(home) / "prod"
    assert json.loads(result.stdout)["deploymentDir"] == str(new_dir)
    assert legacy_dir.parent.is_dir()


@pytest.mark.openspec("launcher-path-migration", "deployment-directory-resolution")
def test_kept_legacy_deployment_warns_and_the_command_runs(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a deployment name present at both the legacy and the new location
    home = tmp_path / "home"
    legacy_dir = _seed_legacy_deployment(home, "prod")
    new_dir = deployments_root(home) / "prod"
    new_dir.mkdir(parents=True)

    # When a command selects that deployment by name
    result = _run(exasol_path, home, "status", "--json", "--deployment", "prod")

    # Then it warns naming both paths and runs against the new location
    assert result.returncode == 0, result.stderr
    assert f"Warning: kept {legacy_dir}" in result.stderr
    assert str(new_dir) in result.stderr
    assert json.loads(result.stdout)["deploymentDir"] == str(new_dir)
    assert (legacy_dir / "marker.txt").read_text() == "state"


@pytest.mark.openspec("deployment-directory-resolution")
def test_named_selection_uses_kept_legacy_deployment(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a named deployment kept at the legacy location
    home = tmp_path / "home"
    legacy_dir = _seed_kept_legacy_deployment(home, "prod")

    # When status selects the deployment by name
    result = _run(exasol_path, home, "status", "--json", "--deployment", "prod")

    # Then status uses the legacy path with its ordinary selected-directory notice
    assert result.returncode == 0, result.stderr
    assert json.loads(result.stdout)["deploymentDir"] == str(legacy_dir)
    notice = f'Using named deployment directory "prod": {legacy_dir}'
    assert result.stderr.count(notice) == 1
    assert legacy_dir.is_dir()


@pytest.mark.openspec("deployment-directory-resolution")
def test_implicit_default_selection_uses_kept_legacy_deployment(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a default deployment kept at the legacy location and an unrelated cwd
    home = tmp_path / "home"
    legacy_dir = _seed_kept_legacy_deployment(home, "default")
    cwd = tmp_path / "work"
    cwd.mkdir()

    # When status selects the implicit default deployment
    result = _run(exasol_path, home, "status", "--json", cwd=cwd)

    # Then status uses the legacy path with its ordinary selected-directory notice
    assert result.returncode == 0, result.stderr
    assert json.loads(result.stdout)["deploymentDir"] == str(legacy_dir)
    prefix = "Using default deployment directory: "
    notice = f"{prefix}{legacy_dir}"
    assert result.stderr.count(notice) == 1
    assert legacy_dir.is_dir()


@pytest.mark.openspec("sql-history-storage")
def test_legacy_history_file_is_migrated(exasol_path: str, tmp_path: Path) -> None:
    # Given a history file at the legacy location only
    home = tmp_path / "home"
    legacy_history = _legacy_history_path(home)
    legacy_history.parent.mkdir(parents=True)
    legacy_history.write_text("SELECT 1;\n")

    # When any command runs
    result = _run(exasol_path, home, "deployments", "list", "--json")

    # Then the history file is at the new location with its contents
    assert result.returncode == 0, result.stderr
    new_history = deployments_root(home).parent / "history" / "exasol_history"
    assert new_history.read_text() == "SELECT 1;\n"
    assert not legacy_history.exists()


@pytest.mark.openspec("launcher-path-migration", "deployment-directory-resolution")
def test_daily_migration_guidance_survives_json_and_is_not_repeated(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a locked legacy deployment whose ordinary selection remains usable
    home = tmp_path / "home"
    legacy_dir = _seed_kept_legacy_deployment(home, "prod")

    # When JSON runs before the day's text invocations
    structured = _run(exasol_path, home, "status", "--json", "-d", "prod")
    assert structured.returncode == 0, structured.stderr
    assert json.loads(structured.stdout)["deploymentDir"] == str(legacy_dir)
    assert "Migration pending" not in structured.stderr
    assert not list(legacy_dir.glob(".launcher-path-migration-reminder-*"))
    first = _run(exasol_path, home, "deployments", "list")
    repeated = _run(exasol_path, home, "status", "-d", "prod")

    # Then redirected text output gets one CTA on stderr for that deployment
    assert first.returncode == 0, first.stderr
    assert repeated.returncode == 0, repeated.stderr
    assert first.stderr.count(f"Migration pending for {legacy_dir}") == 1
    assert "Support for the old location is temporary" in first.stderr
    assert "If no older launcher version is running" in first.stderr
    assert str(deployments_root(home) / "prod") in first.stderr
    assert "Migration pending" not in first.stdout
    assert "Migration pending" not in repeated.stderr
    assert "Warning: Using" not in repeated.stderr


@pytest.mark.openspec("launcher-path-migration")
def test_daily_migration_guidance_uses_each_deployments_saved_date(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a previous-day claim and a future claim on separate legacy deployments
    home = tmp_path / "home"
    due = _seed_kept_legacy_deployment(home, "due")
    future = _seed_kept_legacy_deployment(home, "future")
    today = datetime.now(tz=UTC).astimezone().date()
    yesterday = today - timedelta(days=1)
    tomorrow = today + timedelta(days=1)
    old_marker = due / f".launcher-path-migration-reminder-{yesterday.isoformat()}"
    old_marker.touch()
    (future / f".launcher-path-migration-reminder-{tomorrow.isoformat()}").touch()

    # When an invocation encounters both deployments
    result = _run(exasol_path, home, "deployments", "list")

    # Then only the due deployment receives guidance and older state is retired
    assert result.returncode == 0, result.stderr
    assert f"Migration pending for {due}" in result.stderr
    assert f"Migration pending for {future}" not in result.stderr
    assert not old_marker.exists()


@pytest.mark.openspec("launcher-path-migration")
def test_a_daily_reminder_does_not_delay_later_migration(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a legacy deployment that already received today's reminder
    home = tmp_path / "home"
    legacy_dir = _seed_kept_legacy_deployment(home, "prod")
    first = _run(exasol_path, home, "deployments", "list")
    assert first.returncode == 0, first.stderr
    assert "Migration pending" in first.stderr
    (legacy_dir / ".dirmutex.shared.1").unlink()

    # When the next command retries after the lock is released
    result = _run(exasol_path, home, "status", "--json", "-d", "prod")

    # Then it moves immediately and retires migration-specific reminder state
    current = deployments_root(home) / "prod"
    assert result.returncode == 0, result.stderr
    assert json.loads(result.stdout)["deploymentDir"] == str(current)
    assert not legacy_dir.exists()
    assert (current / "marker.txt").read_text() == "state"
    assert not list(current.glob(".launcher-path-migration-reminder-*"))


@pytest.mark.openspec("launcher-path-migration")
@pytest.mark.parametrize(
    "args",
    [("status", "--unknown-option"), ("status", "--help"), ("completion", "bash")],
)
def test_rejected_commands_help_and_completion_preserve_the_daily_reminder(
    exasol_path: str, tmp_path: Path, args: tuple[str, ...]
) -> None:
    # Given a legacy deployment whose reminder has not yet been shown
    home = tmp_path / "home"
    legacy_dir = _seed_kept_legacy_deployment(home, "prod")

    # When a command is rejected or only renders help/completion
    _run(exasol_path, home, *args)

    # Then the next ordinary text invocation still gets its daily reminder
    assert not list(legacy_dir.glob(".launcher-path-migration-reminder-*"))
    result = _run(exasol_path, home, "deployments", "list")
    assert result.returncode == 0, result.stderr
    assert f"Migration pending for {legacy_dir}" in result.stderr


@pytest.mark.openspec("launcher-path-migration")
def test_concurrent_invocations_both_migrate_and_leave_no_lock(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given legacy deployments
    home = tmp_path / "home"
    names = [f"d{index}" for index in range(CONCURRENT_DEPLOYMENT_COUNT)]
    for name in names:
        _seed_legacy_deployment(home, name)

    # When two invocations start at the same time
    launchers = [
        subprocess.Popen(
            [str(Path(exasol_path).resolve()), "deployments", "list", "--json"],
            env=env_without_container_engines(home),
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        for _ in range(2)
    ]
    outputs = [
        launcher.communicate(timeout=WAIT_TIMEOUT_SECONDS) for launcher in launchers
    ]

    # Then both proceed without a warning, every deployment is at its new
    # location, and none is in use afterwards
    for launcher, (_, stderr) in zip(launchers, outputs, strict=True):
        assert launcher.returncode == 0, stderr
        assert "Warning" not in stderr
        assert "Migration pending" not in stderr
    for name in names:
        assert (deployments_root(home) / name / "marker.txt").read_text() == "state"
    listing = _run(
        exasol_path,
        home,
        "deployments",
        "list",
        "--json",
        env=env_without_container_engines(home),
    )
    assert listing.returncode == 0, listing.stderr
    statuses = {entry["name"]: entry["status"] for entry in json.loads(listing.stdout)}
    assert sorted(statuses) == sorted(names)
    assert "operation_in_progress" not in statuses.values()


def _seed_legacy_local_deployment(exasol_path: str, tmp_path: Path, home: Path) -> Path:
    """Move a local deployment recorded as running to the legacy location."""
    initialized = tmp_path / "initialized"
    run_command(
        [
            exasol_path,
            "init",
            "local",
            *container_engine_args("podman"),
            "--deployment-dir",
            str(initialized),
            "--no-launcher-version-check",
        ],
        env=env_without_container_engines(home),
    )
    record_running_local_deployment(initialized, db_port=1)
    legacy_dir = home / ".exasol" / "personal" / "deployments" / "prod"
    legacy_dir.parent.mkdir(parents=True)
    shutil.move(initialized, legacy_dir)
    return legacy_dir


@contextlib.contextmanager
def _stderr_lines(process: subprocess.Popen[str]) -> Iterator[list[str]]:
    lines: list[str] = []
    stderr = process.stderr
    assert stderr is not None
    reader = threading.Thread(target=lambda: lines.extend(stderr), daemon=True)
    reader.start()
    try:
        yield lines
    finally:
        reader.join(timeout=WAIT_TIMEOUT_SECONDS)


@pytest.mark.openspec("launcher-path-migration")
@pytest.mark.skipif(
    not sys.platform.startswith("linux"),
    reason="uses a POSIX fake Podman that only Linux local deployments call",
)
def test_invocation_waits_for_another_migration(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a launcher that moves a legacy history file and then hangs while it
    # checks a legacy deployment
    home = tmp_path / "home"
    legacy_dir = _seed_legacy_local_deployment(exasol_path, tmp_path, home)
    legacy_history = _legacy_history_path(home)
    legacy_history.parent.mkdir(parents=True, exist_ok=True)
    legacy_history.write_text("SELECT 1;\n")
    started = tmp_path / "podman-started"
    migrating = subprocess.Popen(
        [exasol_path, "deployments", "list"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        env=env_without_container_engines(home)
        | fake_container_engines(
            tmp_path / "hanging", podman_script=f"touch '{started}'\nexec sleep 600"
        ),
        start_new_session=True,
    )
    try:
        deadline = time.monotonic() + WAIT_TIMEOUT_SECONDS
        while not started.exists():
            assert migrating.poll() is None, "the migrating launcher exited early"
            assert time.monotonic() < deadline, "the migrating launcher did not migrate"
            time.sleep(0.1)

        # When another launcher starts
        waiting = subprocess.Popen(
            [exasol_path, "deployments", "list", "--json"],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            env=env_without_container_engines(home),
        )
        with _stderr_lines(waiting) as lines:
            deadline = time.monotonic() + WAIT_TIMEOUT_SECONDS
            while not any(WAITING_NOTICE in line for line in lines):
                assert waiting.poll() is None, "the second launcher did not wait"
                assert time.monotonic() < deadline, "the second launcher said nothing"
                time.sleep(0.1)
            os.killpg(migrating.pid, signal.SIGKILL)
            migrating.wait()
            assert waiting.stdout is not None
            stdout = waiting.stdout.read()
            waiting.wait(timeout=WAIT_TIMEOUT_SECONDS)

        # Then it says that it waits, and runs its command after the migration
        assert waiting.returncode == 0, "".join(lines)
        assert [entry["path"] for entry in json.loads(stdout)] == [str(legacy_dir)]
    finally:
        with contextlib.suppress(ProcessLookupError):
            os.killpg(migrating.pid, signal.SIGKILL)
        migrating.wait()
