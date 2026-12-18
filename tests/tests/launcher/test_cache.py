# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Resource cache CLI: list, clean, unlock, diag, locking, output (offline)."""

import contextlib
import http.server
import json
import subprocess
import sys
import threading
from collections.abc import Iterator
from pathlib import Path
from subprocess import CalledProcessError
from typing import Final

import pytest

from tests.testcase_helpers import first_infrastructure_preset_id_or_skip, run_command

from .helpers import env_with_home, env_without_container_engines

pytestmark = pytest.mark.openspec("resource-cache")

OLDER_VERSION_MARKER: Final = ".dirmutex.exclusive"
HOLDER_TIMEOUT_SECONDS: Final = 60


def test_cache_list_text_output(exasol_path: str) -> None:
    # When the cache is listed as text
    output = run_command([exasol_path, "cache", "list"]).stdout

    # Then it reports the cache root
    assert "Cache root:" in output


def test_cache_list_json_reports_entry_metadata(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given
    preset = first_infrastructure_preset_id_or_skip(exasol_path)
    target = tmp_path / "preset"
    target.mkdir()
    run_command(
        [
            exasol_path,
            "presets",
            "export",
            preset,
            "--type",
            "infrastructure",
            "--to",
            str(target),
        ]
    )

    # When the cache is listed as JSON
    output = run_command([exasol_path, "cache", "list", "--json"]).stdout

    # Then
    data = json.loads(output)
    assert isinstance(data, list)
    assert data
    assert {"createdAt", "url", "identity"} <= data[0].keys()


def test_cache_clean_dry_run_removes_nothing(exasol_path: str) -> None:
    # When clean is run in dry-run mode
    output = run_command([exasol_path, "cache", "clean", "--dry-run"]).stdout

    # Then it only previews the removal
    assert "Would remove" in output


def test_cache_clean_selectors_are_mutually_exclusive(exasol_path: str) -> None:
    # When incompatible selectors are combined
    with pytest.raises(CalledProcessError) as exc:
        run_command([exasol_path, "cache", "clean", "--invalid", "--all"])

    # Then it is rejected as a mutually-exclusive-flags error
    stderr = (exc.value.stderr or "").lower()
    assert "none of the others can be" in stderr


@pytest.mark.parametrize("mode", ["--incomplete", "--all"])
def test_cache_clean_reports_mode_summary(exasol_path: str, mode: str) -> None:
    # When a real cleanup mode runs
    output = run_command([exasol_path, "cache", "clean", mode]).stdout

    # Then it reports how many artifacts were removed and the mode
    assert "removed" in output.lower() or "remove" in output.lower()
    assert "mode:" in output.lower()


def _cache_root(exasol_path: str, home: Path) -> Path:
    report = run_command(
        [exasol_path, "diag", "cache"], env=env_without_container_engines(home)
    )
    prefix = "Cache root: "
    line = next(line for line in report.stdout.splitlines() if line.startswith(prefix))
    return Path(line.removeprefix(prefix))


def _cache_unlock(exasol_path: str, home: Path) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [exasol_path, "cache", "unlock"],
        capture_output=True,
        text=True,
        encoding="utf-8",
        check=False,
        timeout=120,
        env=env_without_container_engines(home),
    )


def test_cache_unlock_removes_an_older_version_lock(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a cache lock that an older launcher version left
    home = tmp_path / "home"
    cache_root = _cache_root(exasol_path, home)
    cache_root.mkdir(parents=True, exist_ok=True)
    marker = cache_root / OLDER_VERSION_MARKER
    marker.touch()

    # When the cache is unlocked
    result = _cache_unlock(exasol_path, home)

    # Then the lock is gone, which the launcher reports on stderr
    assert result.returncode == 0, result.stderr
    assert "Removed the resource cache lock" in result.stderr
    assert result.stdout == ""
    assert not marker.exists()
    report = run_command(
        [exasol_path, "diag", "cache"], env=env_without_container_engines(home)
    )
    assert "Lock status: unlocked" in report.stdout


def test_cache_unlock_reports_that_there_was_no_lock(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given a cache without a lock of an older launcher version
    home = tmp_path / "home"

    # When the cache is unlocked
    result = _cache_unlock(exasol_path, home)

    # Then the launcher reports on stderr that there was nothing to remove
    assert result.returncode == 0, result.stderr
    assert "There was no resource cache lock" in result.stderr


class _StalledDownload(http.server.BaseHTTPRequestHandler):
    """Answer a download with headers only, then keep the connection open."""

    requested: threading.Event
    release: threading.Event

    def do_HEAD(self) -> None:
        self.send_response(200)
        self.send_header("Content-Length", "1000000")
        self.end_headers()

    def do_GET(self) -> None:
        self.do_HEAD()
        self.wfile.flush()
        self.requested.set()
        self.release.wait(timeout=HOLDER_TIMEOUT_SECONDS)

    def log_message(self, *_args: object) -> None:
        pass


@contextlib.contextmanager
def _stalled_download_server() -> Iterator[tuple[str, threading.Event]]:
    requested = threading.Event()
    release = threading.Event()
    handler = type(
        "Handler", (_StalledDownload,), {"requested": requested, "release": release}
    )
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield f"http://127.0.0.1:{server.server_address[1]}", requested
    finally:
        release.set()
        server.shutdown()
        server.server_close()


def test_cache_unlock_fails_while_this_version_uses_the_cache(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given an init that downloads its preset into the cache
    home = tmp_path / "home"
    with _stalled_download_server() as (base_url, requested):
        init = subprocess.Popen(
            [
                exasol_path,
                "init",
                f"{base_url}/preset.tar.gz",
                "--deployment-dir",
                str(tmp_path / "deployment"),
            ],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            env=env_without_container_engines(home),
        )
        try:
            assert requested.wait(timeout=HOLDER_TIMEOUT_SECONDS), (
                "init did not download"
            )

            # When the cache is unlocked
            result = _cache_unlock(exasol_path, home)
        finally:
            init.kill()
            init.wait()

    # Then it fails with an in-use error naming the init
    assert result.returncode != 0
    assert "resource cache" in result.stderr
    assert "is in use by `exasol init`" in result.stderr
    assert f"process {init.pid}" in result.stderr


def test_diag_cache_reports_status_fields(exasol_path: str) -> None:
    # When the diagnostic report is generated
    output = run_command([exasol_path, "diag", "cache"]).stdout

    # Then it includes the expected status fields
    for field in [
        "Cache root:",
        "Config status:",
        "Index status:",
        "Lock status:",
        "Artifacts:",
        "Total size:",
    ]:
        assert field in output, f"missing {field!r} in diag cache report"


def test_diag_cache_does_not_mutate(exasol_path: str) -> None:
    # Given an initial cache listing
    before = run_command([exasol_path, "cache", "list"]).stdout

    # When diag cache runs
    run_command([exasol_path, "diag", "cache"])

    # Then the cache listing is unchanged (the command is read-only)
    after = run_command([exasol_path, "cache", "list"]).stdout
    assert before == after


def test_cache_paths_and_legacy_configuration_use_platform_locations(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given cache settings in the released legacy layout
    home = tmp_path / "home"
    retention_days = 17
    settings = f"retention_days: {retention_days}\n"
    legacy_config = home / ".exasol" / "personal" / "runtime-artifacts.yaml"
    legacy_config.parent.mkdir(parents=True)
    legacy_config.write_text(settings)
    if sys.platform == "win32":
        config = home / "AppData" / "Roaming" / "exasol" / "launcher" / "resources.yaml"
        cache = home / "AppData" / "Local" / "exasol" / "launcher" / "resources"
    elif sys.platform == "darwin":
        config = home / ".exasol" / "launcher" / "resources.yaml"
        cache = home / "Library" / "Caches" / "exasol" / "launcher" / "resources"
    else:
        config = home / ".config" / "exasol" / "launcher" / "resources.yaml"
        cache = home / ".cache" / "exasol" / "launcher" / "resources"

    # When the user inspects the cache
    result = run_command([exasol_path, "diag", "cache"], env=env_with_home(home))

    # Then the report and migrated settings use the platform's final paths
    assert f"Config file: {config}" in result.stdout
    assert f"Cache root: {cache}" in result.stdout
    assert f"Config status: ok (retention_days={retention_days})" in result.stdout
    assert config.read_text() == settings
    assert not legacy_config.exists()


NOISY_LINES = ("using deployment directory", "deployment log file")


def test_default_output_is_quiet_but_debug_and_log_are_verbose(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given an initialized deployment directory
    deployment_dir = tmp_path / "deployment"
    deployment_dir.mkdir()
    dir_flag = ["--deployment-dir", str(deployment_dir)]
    run_command([exasol_path, "init", "aws", *dir_flag, "--no-launcher-version-check"])

    # When status runs at default verbosity
    default_run = run_command([exasol_path, "status", "--json", *dir_flag])
    default_console = default_run.stdout + default_run.stderr

    # Then the noisy diagnostics are absent from the console
    for line in NOISY_LINES:
        assert line not in default_console

    # When status runs at debug verbosity
    debug_run = run_command(
        [exasol_path, "--log-level", "debug", "status", "--json", *dir_flag]
    )

    # Then the deployment-directory diagnostic reappears
    assert "using deployment directory" in (debug_run.stdout + debug_run.stderr)

    # Then the deployment log file always records the diagnostics that stay off
    # the default console (e.g. the "deployment log file" lifecycle lines)
    log_text = (deployment_dir / "deployment.log").read_text()
    assert "deployment log file" in log_text
