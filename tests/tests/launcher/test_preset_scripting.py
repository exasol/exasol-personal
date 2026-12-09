# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Launcher tests for preset scripts.

The presets only run local commands and publish a placeholder node, so no
cloud resources or database are involved.
"""

import contextlib
import json
import os
import platform
import signal
import subprocess
import sys
import time
from pathlib import Path
from typing import Any, Final

import pytest

from .helpers import run_command

pytestmark = pytest.mark.openspec("preset-scripting")

FIXTURES: Final = Path(__file__).resolve().parents[1] / "fixtures" / "presets"
SCRIPTING: Final = FIXTURES / "scripting"
OPERATION_START_TIMEOUT_SECONDS: Final = 120
STOP_TIMEOUT_SECONDS: Final = 60
HEARTBEAT_QUIET_SECONDS: Final = 2.0


def _preset(name: str) -> str:
    return str(SCRIPTING / name)


# Presets whose commands run this test's Python interpreter
PYTHON_PRESETS: Final = {
    "recorder",
    "commands",
    "failing-command",
    "checked-exit",
    "endless-command",
}


def _python_args(*presets: str) -> list[str]:
    return ["--python", sys.executable] if PYTHON_PRESETS & set(presets) else []


def _launcher(
    exasol_path: str,
    command: str,
    deployment_dir: Path,
    *args: str,
    env: dict[str, str] | None = None,
) -> subprocess.CompletedProcess[str]:
    """Run a launcher command and return its result without checking it."""
    return subprocess.run(
        [
            exasol_path,
            command,
            *args,
            "--deployment-dir",
            str(deployment_dir),
        ],
        capture_output=True,
        text=True,
        encoding="utf-8",
        check=False,
        env=env if env is not None else os.environ.copy(),
    )


def _install(
    exasol_path: str,
    deployment_dir: Path,
    *presets: str,
    env: dict[str, str] | None = None,
) -> subprocess.CompletedProcess[str]:
    return _launcher(
        exasol_path,
        "install",
        deployment_dir,
        *[_preset(name) for name in presets],
        *_python_args(*presets),
        "--auto-approve",
        "--no-launcher-version-check",
        env=env,
    )


def _init(
    exasol_path: str, deployment_dir: Path, *presets: str, extra: tuple[str, ...] = ()
) -> None:
    run_command(
        [
            exasol_path,
            "init",
            *[_preset(name) for name in presets],
            *_python_args(*presets),
            *extra,
            "--deployment-dir",
            str(deployment_dir),
            "--no-launcher-version-check",
        ]
    )


def _status(exasol_path: str, deployment_dir: Path) -> str:
    result = run_command(
        [exasol_path, "status", "--deployment-dir", str(deployment_dir), "--json"]
    )
    status: str = json.loads(result.stdout)["status"]
    return status


def _calls(deployment_dir: Path) -> list[str]:
    calls = deployment_dir / "calls.txt"
    return calls.read_text().splitlines() if calls.exists() else []


def _log_records(stderr: str) -> list[dict[str, Any]]:
    records = []
    for line in stderr.splitlines():
        with contextlib.suppress(json.JSONDecodeError):
            record = json.loads(line)
            if isinstance(record, dict):
                records.append(record)
    return records


def _assert_succeeded(result: subprocess.CompletedProcess[str]) -> None:
    assert result.returncode == 0, f"stdout:\n{result.stdout}\nstderr:\n{result.stderr}"


def test_deploy_runs_deploy_then_install_function(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"
    _init(exasol_path, deployment_dir, "recorder")

    # When
    result = _launcher(exasol_path, "deploy", deployment_dir, "--auto-approve")

    # Then
    _assert_succeeded(result)
    assert _calls(deployment_dir)[-2:] == ["deploy", "install"]


def test_stop_without_stop_function_runs_no_preset_behavior(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"
    _assert_succeeded(_install(exasol_path, deployment_dir, "recorder"))
    calls_before = _calls(deployment_dir)

    # When
    result = _launcher(exasol_path, "stop", deployment_dir)

    # Then
    _assert_succeeded(result)
    assert _status(exasol_path, deployment_dir) == "stopped"
    assert _calls(deployment_dir) == calls_before


def test_install_completes_with_preset_without_script(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "recorder", "no-script")

    # Then
    _assert_succeeded(result)
    assert (deployment_dir / "presets" / "no-script" / "preset.yaml").is_file()
    assert _calls(deployment_dir)[-2:] == ["deploy", "install"]


def test_failed_prepare_on_start_keeps_previous_status(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"
    _assert_succeeded(_install(exasol_path, deployment_dir, "recorder"))
    _assert_succeeded(_launcher(exasol_path, "stop", deployment_dir))
    status_before = _status(exasol_path, deployment_dir)
    (deployment_dir / "refuse-prepare").touch()

    # When
    result = _launcher(exasol_path, "start", deployment_dir)

    # Then
    assert result.returncode != 0
    assert "prepare refused" in result.stderr
    assert _status(exasol_path, deployment_dir) == status_before


def test_supplied_variable_value_reaches_script(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    _init(exasol_path, deployment_dir, "recorder", extra=("--greeting", "good day"))

    # Then
    assert _calls(deployment_dir) == ["init greeting=good day"]


def test_default_variable_value_reaches_script(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    _init(exasol_path, deployment_dir, "recorder")

    # Then
    assert _calls(deployment_dir) == ["init greeting=hello"]


@pytest.mark.skipif(
    sys.platform == "darwin", reason="the variable applies on macOS, so it is listed"
)
def test_help_omits_variable_for_another_platform(exasol_path: str) -> None:
    # Given
    preset = _preset("recorder")

    # When
    result = run_command([exasol_path, "install", preset, "--help"])

    # Then
    assert "--greeting" in result.stdout
    assert "--mac-only" not in result.stdout


def test_manifest_variable_reaches_opentofu_configuration(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"
    _init(
        exasol_path,
        deployment_dir,
        "tofu-variables",
        extra=("--greeting", "hello from the manifest"),
    )

    # When
    result = _launcher(exasol_path, "deploy", deployment_dir, "--auto-approve")

    # Then
    _assert_succeeded(result)
    greeting = deployment_dir / "presets" / "tofu-variables" / "greeting.txt"
    assert greeting.read_text() == "hello from the manifest"


def test_command_argument_with_spaces_stays_one_argument(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "commands")

    # Then
    _assert_succeeded(result)
    arguments = json.loads((deployment_dir / "arguments.json").read_text())
    assert arguments == ["two words", "plain"]


@pytest.mark.skipif(
    sys.platform != "win32", reason="the Windows command interpreter is needed"
)
def test_shell_command_runs_through_windows_command_interpreter(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "commands")

    # Then: only the Windows command interpreter expands %OS%
    _assert_succeeded(result)
    assert (deployment_dir / "shell.txt").read_text().strip() == "Windows_NT"


def test_resource_executable_matches_host_platform(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"
    machine = "arm64" if platform.machine().lower() in {"arm64", "aarch64"} else "amd64"
    host_os = {"win32": "windows", "darwin": "darwin"}.get(sys.platform, "linux")

    # When
    result = _install(exasol_path, deployment_dir, "dependent")

    # Then
    _assert_succeeded(result)
    tool_output = (deployment_dir / "tool.txt").read_text().strip()
    assert tool_output == f"{host_os}-{machine}"


def test_provider_credential_reaches_command(exasol_path: str, tmp_path: Path) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"
    env = os.environ.copy()
    env["IONOS_TOKEN"] = "token-from-the-environment"  # noqa: S105

    # When
    result = _install(exasol_path, deployment_dir, "commands", env=env)

    # Then
    _assert_succeeded(result)
    credential = (deployment_dir / "credential.txt").read_text()
    assert credential == "token-from-the-environment"


def test_matching_output_line_is_reported_with_its_message(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "commands")

    # Then
    _assert_succeeded(result)
    messages = [record.get("msg") for record in _log_records(result.stderr)]
    assert "Installing" in messages


def test_error_pattern_reports_error_without_failing_command(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "commands")

    # Then
    _assert_succeeded(result)
    errors = [
        record
        for record in _log_records(result.stderr)
        if record.get("msg") == "disk almost full"
    ]
    assert [record.get("level") for record in errors] == ["ERROR"]


def test_message_from_crlf_line_has_no_carriage_return(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "commands")

    # Then
    _assert_succeeded(result)
    messages = [record.get("msg", "") for record in _log_records(result.stderr)]
    assert "Configuring" in messages
    assert not any("\r" in message for message in messages)


def test_invalid_pattern_fails_before_any_preset_function_runs(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "recorder", "invalid-pattern")

    # Then
    assert result.returncode != 0
    assert "STEP: (unclosed" in result.stderr
    assert _calls(deployment_dir) == []


def test_script_uses_function_loaded_from_dependency(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "dependent")

    # Then
    _assert_succeeded(result)
    greeting = deployment_dir / "presets" / "dependent" / "greeting.txt"
    assert greeting.read_text() == "greeting from the library"


def test_load_from_undeclared_dependency_fails(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "undeclared-load")

    # Then
    assert result.returncode != 0
    assert "undeclared-helpers" in result.stderr


def test_failing_command_fails_deploy_and_records_failure(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"
    _init(exasol_path, deployment_dir, "failing-command")

    # When
    result = _launcher(exasol_path, "deploy", deployment_dir, "--auto-approve")

    # Then
    assert result.returncode != 0
    assert "the disk is full" in result.stderr
    assert _status(exasol_path, deployment_dir) == "deployment_failed"


def test_script_failure_message_is_reported(exasol_path: str, tmp_path: Path) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "failing-script")

    # Then
    assert result.returncode != 0
    assert "the quota for this deployment is exhausted" in result.stderr


def test_unchecked_command_returns_exit_code_and_output(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"

    # When
    result = _install(exasol_path, deployment_dir, "checked-exit")

    # Then
    _assert_succeeded(result)
    recorded = json.loads(
        (deployment_dir / "presets" / "checked-exit" / "result.json").read_text()
    )
    assert recorded == {"code": 4, "stdout": "partial result"}


def test_debug_log_shows_script_location_of_failure(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"
    _init(exasol_path, deployment_dir, "failing-script")

    # When
    result = _launcher(
        exasol_path,
        "deploy",
        deployment_dir,
        "--auto-approve",
        "--log-level",
        "debug",
    )

    # Then
    assert result.returncode != 0
    assert "preset.star:2" in result.stderr


@pytest.mark.skipif(
    sys.platform.startswith("win"), reason="POSIX signals are needed to interrupt"
)
def test_interrupted_deploy_stops_command_and_is_recorded(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    deployment_dir = tmp_path / "deployment"
    _init(exasol_path, deployment_dir, "endless-command")
    heartbeat = deployment_dir / "heartbeat"
    process = subprocess.Popen(
        [
            exasol_path,
            "deploy",
            "--deployment-dir",
            str(deployment_dir),
            "--auto-approve",
        ],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        start_new_session=True,
    )
    try:
        deadline = time.monotonic() + OPERATION_START_TIMEOUT_SECONDS
        while not heartbeat.exists():
            if time.monotonic() > deadline:
                pytest.fail("the endless command did not start")
            time.sleep(0.1)

        # When
        os.kill(process.pid, signal.SIGINT)
        returncode = process.wait(timeout=STOP_TIMEOUT_SECONDS)

        # Then
        assert returncode != 0
        before = heartbeat.stat().st_mtime_ns
        time.sleep(HEARTBEAT_QUIET_SECONDS)
        assert heartbeat.stat().st_mtime_ns == before, "the command still runs"
        assert _status(exasol_path, deployment_dir) == "interrupted"
    finally:
        with contextlib.suppress(ProcessLookupError):
            os.killpg(process.pid, signal.SIGKILL)
        process.wait()
