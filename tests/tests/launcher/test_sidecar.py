# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

import json
from pathlib import Path
from subprocess import CalledProcessError
from typing import Any

import pytest
import yaml

from framework.sidecars import saved_sidecar_path

from .helpers import run_command

pytestmark = pytest.mark.openspec("sidecar-configuration", "sidecar-lifecycle")

INVALID_RESTART_POLICY = "container:\n  image: caddy:2\n  restartPolicy: Sometimes\n"


def _write_saved(directory: Path, name: str, content: str) -> Path:
    path = saved_sidecar_path(directory, name)
    path.parent.mkdir(exist_ok=True)
    path.write_text(content, encoding="utf-8")
    return path


def _saved(directory: Path, name: str) -> dict[str, Any]:
    return dict(
        yaml.safe_load(saved_sidecar_path(directory, name).read_text(encoding="utf-8"))
    )


@pytest.fixture
def sidecar_directory(exasol_path: str, tmp_path: Path) -> Path:
    directory = tmp_path / "deployment"
    run_command(
        [
            exasol_path,
            "init",
            "local",
            "--deployment-dir",
            str(directory),
            "--no-launcher-version-check",
        ]
    )
    return directory


def test_sidecar_unsupported_deployment_type(exasol_path: str, tmp_path: Path) -> None:
    # Given
    directory = tmp_path / "cloud"
    selection = ["--deployment-dir", str(directory)]
    run_command(
        [
            exasol_path,
            "init",
            "aws",
            "ubuntu",
            *selection,
            "--no-launcher-version-check",
        ]
    )
    definition = "container:\n  image: caddy:2\n"
    saved = _write_saved(directory, "example", definition)
    # When
    with pytest.raises(CalledProcessError) as failure:
        run_command([exasol_path, "sidecar", "enable", "example", *selection])
    # Then
    assert "not supported for this deployment type" in failure.value.stderr
    assert saved.read_text(encoding="utf-8") == definition


def test_sidecar_saved_definition_commands(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(sidecar_directory, "saved", "container:\n  image: caddy:2\n")
    selection = ["--deployment-dir", str(sidecar_directory), "--json"]
    # When
    enabled = json.loads(
        run_command([exasol_path, "sidecar", "enable", "saved", *selection]).stdout
    )
    status = json.loads(
        run_command([exasol_path, "sidecar", "status", "saved", *selection]).stdout
    )
    disabled = json.loads(
        run_command([exasol_path, "sidecar", "disable", "saved", *selection]).stdout
    )
    repeated = json.loads(
        run_command([exasol_path, "sidecar", "disable", "saved", *selection]).stdout
    )
    # Then
    assert enabled == status
    assert enabled["enabled"]
    assert not enabled["running"]
    assert enabled["endpoints"] == []
    assert not disabled["enabled"]
    assert not disabled["running"]
    assert repeated["nothingToRemove"] is True
    assert not repeated["enabled"]
    saved = _saved(sidecar_directory, "saved")
    assert saved["enabled"] is False
    assert saved["container"]["image"] == "caddy:2"
    log = (sidecar_directory / "deployment.log").read_text(encoding="utf-8")
    for operation in ["enable", "status", "disable"]:
        assert f"command={operation}" in log


@pytest.mark.parametrize("operation", ["enable", "disable"])
def test_sidecar_name_argument_is_required(exasol_path: str, operation: str) -> None:
    # When
    with pytest.raises(CalledProcessError) as failure:
        run_command([exasol_path, "sidecar", operation])
    # Then
    assert "accepts 1 arg(s)" in failure.value.stderr


def test_sidecar_status_without_a_name_reports_every_enabled_sidecar(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(sidecar_directory, "second", "container:\n  image: caddy:2\n")
    _write_saved(sidecar_directory, "first", "container:\n  image: caddy:2\n")
    selection = ["--deployment-dir", str(sidecar_directory), "--json"]
    # When
    reported = json.loads(
        run_command([exasol_path, "sidecar", "status", *selection]).stdout
    )
    # Then
    assert [entry["name"] for entry in reported] == ["first", "second"]
    assert all(entry["enabled"] for entry in reported)


def _reported_enablement(
    exasol_path: str, directory: Path
) -> tuple[bool, bool, list[str]]:
    selection = ["--deployment-dir", str(directory), "--json"]
    listed = json.loads(
        run_command([exasol_path, "sidecar", "list", *selection]).stdout
    )
    status = json.loads(
        run_command([exasol_path, "sidecar", "status", "mcp", *selection]).stdout
    )
    every = json.loads(
        run_command([exasol_path, "sidecar", "status", *selection]).stdout
    )
    mcp = next(entry for entry in listed if entry["name"] == "mcp")
    return mcp["enabled"], status["enabled"], [entry["name"] for entry in every]


def test_sidecar_entry_without_enabled_field_is_enabled(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(sidecar_directory, "mcp", "container:\n  image: caddy:2\n")
    # When
    listed, status, _ = _reported_enablement(exasol_path, sidecar_directory)
    # Then
    assert listed is True
    assert status is True


def test_sidecar_disabled_entry_reports_disabled(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(
        sidecar_directory, "mcp", "enabled: false\ncontainer:\n  image: caddy:2\n"
    )
    # When
    listed, status, every = _reported_enablement(exasol_path, sidecar_directory)
    # Then
    assert listed is False
    assert status is False
    assert every == ["mcp"]


def test_sidecar_removal_returns_catalog_sidecar_to_template(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    definition = saved_sidecar_path(sidecar_directory, "mcp")
    selection = ["--deployment-dir", str(sidecar_directory), "--json"]
    run_command([exasol_path, "sidecar", "enable", "mcp", *selection])
    template = _saved(sidecar_directory, "mcp")
    edited = _saved(sidecar_directory, "mcp")
    edited["container"]["ports"][0]["hostPort"] = 14896
    definition.write_text(yaml.safe_dump(edited), encoding="utf-8")
    # When
    run_command([exasol_path, "sidecar", "disable", "mcp", "--remove", *selection])
    removed = not definition.exists()
    run_command([exasol_path, "sidecar", "enable", "mcp", *selection])
    restored = _saved(sidecar_directory, "mcp")
    # Then
    assert removed
    assert restored == template


def test_sidecar_repeated_removal_reports_nothing_to_remove(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(sidecar_directory, "saved", "container:\n  image: caddy:2\n")
    command = [
        exasol_path,
        "sidecar",
        "disable",
        "saved",
        "--remove",
        "--deployment-dir",
        str(sidecar_directory),
    ]
    run_command(command)
    # When
    repeated = run_command(command)
    # Then
    assert "nothing to remove" in repeated.stdout


def test_sidecar_enable_saves_declared_probes_with_defaults(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    selection = ["--deployment-dir", str(sidecar_directory), "--json"]
    # When
    run_command([exasol_path, "sidecar", "enable", "mcp", *selection])
    # Then
    saved = _saved(sidecar_directory, "mcp")
    assert saved["container"]["readinessProbe"] == {
        "httpGet": {"path": "/health", "port": "mcp", "scheme": "HTTP"},
        "periodSeconds": 10,
        "timeoutSeconds": 1,
        "failureThreshold": 6,
    }


def test_sidecar_invalid_probe_names_the_offending_field(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(
        sidecar_directory,
        "saved",
        "container:\n  image: caddy:2\n  readinessProbe: {httpGet: {port: 8080}}\n",
    )
    # When
    with pytest.raises(CalledProcessError) as failure:
        run_command(
            [
                exasol_path,
                "sidecar",
                "status",
                "saved",
                "--deployment-dir",
                str(sidecar_directory),
            ]
        )
    # Then
    assert "sidecars/saved.yaml: container.readinessProbe.httpGet.port" in (
        failure.value.stderr
    )


def test_sidecar_enable_saves_explicit_host_port(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    selection = ["--deployment-dir", str(sidecar_directory)]
    # When
    run_command(
        [exasol_path, "sidecar", "enable", "mcp", "--ports", "mcp:14897", *selection]
    )
    # Then
    ports = _saved(sidecar_directory, "mcp")["container"]["ports"]
    assert ports[0]["hostPort"] == 14897  # noqa: PLR2004


def test_sidecar_enable_with_ports_updates_enabled_sidecar(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    selection = ["--deployment-dir", str(sidecar_directory)]
    run_command(
        [exasol_path, "sidecar", "enable", "mcp", "--ports", "mcp:14897", *selection]
    )
    before = _saved(sidecar_directory, "mcp")
    # When
    run_command(
        [exasol_path, "sidecar", "enable", "mcp", "--ports", "mcp:14898", *selection]
    )
    # Then
    after = _saved(sidecar_directory, "mcp")
    assert after["container"]["ports"][0]["hostPort"] == 14898  # noqa: PLR2004
    after["container"]["ports"][0]["hostPort"] = 14897
    assert after == before


@pytest.mark.parametrize(
    "entry",
    [
        ":14897",
        "unknown:14897",
        "internal:14897",
        "mcp:14897,mcp:14898",
        "mcp:65536",
        "mcp:18563",
        "mcp:18080",
    ],
)
def test_sidecar_invalid_port_entry_names_the_entry(
    exasol_path: str, tmp_path: Path, entry: str
) -> None:
    # Given
    directory = tmp_path / "deployment"
    selection = ["--deployment-dir", str(directory)]
    run_command(
        [
            exasol_path,
            "init",
            "local",
            "--ports",
            "db:18563",
            *selection,
            "--no-launcher-version-check",
        ]
    )
    definition = _write_saved(
        directory,
        "mcp",
        "container:\n  image: caddy:2\n  ports:\n"
        "    - {name: mcp, containerPort: 4896, hostPort: 14896}\n"
        "    - {name: internal, containerPort: 9090}\n",
    )
    _write_saved(
        directory,
        "other",
        "container:\n  image: caddy:2\n  ports:\n"
        "    - {name: http, containerPort: 8080, hostPort: 18080}\n",
    )
    saved = definition.read_text(encoding="utf-8")
    offending = entry.rsplit(",", maxsplit=1)[-1]
    # When
    with pytest.raises(CalledProcessError) as failure:
        run_command(
            [exasol_path, "sidecar", "enable", "mcp", "--ports", entry, *selection]
        )
    # Then
    assert f'"{offending}"' in failure.value.stderr
    assert definition.read_text(encoding="utf-8") == saved


def test_sidecar_config_get_reports_saved_host_ports(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    selection = ["--deployment-dir", str(sidecar_directory)]
    run_command(
        [exasol_path, "sidecar", "enable", "mcp", "--ports", "mcp:14897", *selection]
    )
    # When
    text = run_command([exasol_path, "sidecar", "config", "get", "mcp", *selection])
    data = json.loads(
        run_command(
            [
                exasol_path,
                "sidecar",
                "config",
                "get",
                "mcp",
                "ports",
                "--json",
                *selection,
            ]
        ).stdout
    )
    # Then
    assert "ports = mcp:14897" in text.stdout
    assert data == {"name": "mcp", "ports": "mcp:14897"}


def test_sidecar_config_set_on_stopped_deployment_names_start(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    selection = ["--deployment-dir", str(sidecar_directory)]
    run_command([exasol_path, "sidecar", "enable", "mcp", *selection])
    state_path = sidecar_directory / ".exasolLauncherState.json"
    state = json.loads(state_path.read_text())
    state["currentWorkflowState"] = {"stopped": {}}
    state_path.write_text(json.dumps(state))
    # When
    result = run_command(
        [
            exasol_path,
            "sidecar",
            "config",
            "set",
            "mcp",
            "--ports",
            "mcp:14897",
            *selection,
        ]
    )
    # Then
    assert "run `exasol start` to apply these changes" in result.stderr


def test_sidecar_list_reports_saved_host_ports(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    selection = ["--deployment-dir", str(sidecar_directory)]
    run_command(
        [exasol_path, "sidecar", "enable", "mcp", "--ports", "mcp:14897", *selection]
    )
    # When
    text = run_command([exasol_path, "sidecar", "list", *selection])
    listed = json.loads(
        run_command([exasol_path, "sidecar", "list", "--json", *selection]).stdout
    )
    # Then
    assert "ports = mcp:14897" in text.stdout
    assert next(entry for entry in listed if entry["name"] == "mcp")["ports"] == (
        "mcp:14897"
    )


def test_sidecar_list_reports_an_invalid_file(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    selection = ["--deployment-dir", str(sidecar_directory)]
    _write_saved(sidecar_directory, "mcp", INVALID_RESTART_POLICY)
    # When
    text = run_command([exasol_path, "sidecar", "list", *selection])
    listed = json.loads(
        run_command([exasol_path, "sidecar", "list", "--json", *selection]).stdout
    )
    # Then
    assert "[invalid]\n  Failure: sidecars/mcp.yaml" in text.stdout
    entry = next(entry for entry in listed if entry["name"] == "mcp")
    assert "container.restartPolicy" in entry["error"]
    assert "ports" not in entry


@pytest.mark.parametrize(
    "arguments",
    [["get", "mcp"], ["set", "mcp", "--ports", "mcp:14897"], ["reset", "mcp", "ports"]],
)
def test_sidecar_config_for_unsaved_sidecar_fails(
    exasol_path: str, sidecar_directory: Path, arguments: list[str]
) -> None:
    # When
    with pytest.raises(CalledProcessError) as failure:
        run_command(
            [
                exasol_path,
                "sidecar",
                "config",
                *arguments,
                "--deployment-dir",
                str(sidecar_directory),
            ]
        )
    # Then
    assert "exasol sidecar enable mcp" in failure.value.stderr


def test_sidecar_config_reset_keeps_unnamed_host_port(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(
        sidecar_directory,
        "saved",
        "container:\n  image: caddy:2\n  ports:\n"
        "    - {containerPort: 8080, hostPort: 18080}\n"
        "    - {name: http, containerPort: 8081, hostPort: 18081}\n",
    )
    # When
    result = run_command(
        [
            exasol_path,
            "sidecar",
            "config",
            "reset",
            "saved",
            "ports",
            "--json",
            "--deployment-dir",
            str(sidecar_directory),
        ]
    )
    # Then
    ports = _saved(sidecar_directory, "saved")["container"]["ports"]
    assert ports[0]["hostPort"] == 18080  # noqa: PLR2004
    assert json.loads(result.stdout)["ports"] == f"http:{ports[1]['hostPort']}"


@pytest.mark.openspec("deployment-info-reporting")
def test_info_reports_saved_sidecars(exasol_path: str, sidecar_directory: Path) -> None:
    # Given
    _write_saved(
        sidecar_directory,
        "api",
        "container:\n  image: caddy:2\n"
        "  ports:\n    - {name: http, containerPort: 8080, hostPort: 18080}\n"
        "endpoints:\n  - {port: http, scheme: http, path: /v1}\n",
    )
    _write_saved(
        sidecar_directory, "idle", "enabled: false\ncontainer:\n  image: caddy:2\n"
    )
    _write_saved(sidecar_directory, "broken", INVALID_RESTART_POLICY)
    selection = ["--deployment-dir", str(sidecar_directory)]
    # When
    text = run_command([exasol_path, "info", *selection]).stdout
    data = json.loads(run_command([exasol_path, "info", *selection, "--json"]).stdout)
    # Then
    assert "  api: enabled http://127.0.0.1:18080/v1" in text
    assert "  broken: invalid: sidecars/broken.yaml: container.restartPolicy" in text
    assert "  idle: disabled" in text
    assert "container.restartPolicy" in data["sidecars"].pop(1)["error"]
    assert data["sidecars"] == [
        {
            "name": "api",
            "enabled": True,
            "endpoints": [
                {"ip": "127.0.0.1", "port": 18080, "url": "http://127.0.0.1:18080/v1"}
            ],
        },
        {"name": "idle", "enabled": False, "endpoints": []},
    ]


@pytest.mark.openspec("deployment-info-reporting")
def test_info_reports_no_saved_sidecars(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # When
    data = json.loads(
        run_command(
            [exasol_path, "info", "--deployment-dir", str(sidecar_directory), "--json"]
        ).stdout
    )
    # Then
    assert data["sidecars"] == []


def test_sidecar_invalid_file_blocks_only_its_own_sidecar(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(
        sidecar_directory, "broken", "container:\n  image: caddy:2\n  resources: {}\n"
    )
    _write_saved(
        sidecar_directory, "other", "enabled: false\ncontainer:\n  image: caddy:2\n"
    )
    selection = ["--deployment-dir", str(sidecar_directory), "--json"]
    # When
    enabled = json.loads(
        run_command([exasol_path, "sidecar", "enable", "other", *selection]).stdout
    )
    # Then
    assert enabled["enabled"]
    assert _saved(sidecar_directory, "other")["enabled"] is True


def test_sidecar_removal_deletes_an_invalid_file(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    path = _write_saved(sidecar_directory, "broken", INVALID_RESTART_POLICY)
    # When
    run_command(
        [
            exasol_path,
            "sidecar",
            "disable",
            "broken",
            "--remove",
            "--deployment-dir",
            str(sidecar_directory),
        ]
    )
    # Then
    assert not path.exists()


def test_sidecar_invalid_file_is_reported_with_its_path_and_field(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(sidecar_directory, "broken", INVALID_RESTART_POLICY)
    # When
    with pytest.raises(CalledProcessError) as failure:
        run_command(
            [
                exasol_path,
                "sidecar",
                "status",
                "broken",
                "--deployment-dir",
                str(sidecar_directory),
            ]
        )
    # Then
    assert "sidecars/broken.yaml: container.restartPolicy" in failure.value.stderr


def test_sidecar_status_without_a_name_reports_an_invalid_file(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    _write_saved(sidecar_directory, "broken", INVALID_RESTART_POLICY)
    _write_saved(sidecar_directory, "Database", "container:\n  image: caddy:2\n")
    _write_saved(sidecar_directory, "valid", "container:\n  image: caddy:2\n")
    selection = ["--deployment-dir", str(sidecar_directory)]
    # When
    reported = json.loads(
        run_command([exasol_path, "sidecar", "status", "--json", *selection]).stdout
    )
    text = run_command([exasol_path, "sidecar", "status", *selection]).stdout
    # Then
    assert [entry["name"] for entry in reported] == ["Database", "broken", "valid"]
    assert "not a valid sidecar name" in reported[0]["error"]
    assert "sidecars/broken.yaml: container.restartPolicy" in reported[1]["error"]
    assert "error" not in reported[2]
    failure = "Failure: sidecars/broken.yaml: container.restartPolicy"
    assert f"broken: invalid\n{failure}" in text


def test_sidecar_interrupted_migration_completes_on_the_next_run(
    exasol_path: str, sidecar_directory: Path
) -> None:
    # Given
    legacy = sidecar_directory / "sidecars.yaml"
    legacy.write_text(
        "version: 1\nsidecars:\n"
        "  first:\n    container:\n      image: caddy:2\n"
        "  second:\n    container:\n      image: caddy:2\n",
        encoding="utf-8",
    )
    migrated = _write_saved(
        sidecar_directory, "second", "container:\n  image: caddy:3\n"
    )
    # When
    run_command(
        [
            exasol_path,
            "sidecar",
            "status",
            "--json",
            "--deployment-dir",
            str(sidecar_directory),
        ]
    )
    # Then
    assert not legacy.exists()
    assert _saved(sidecar_directory, "first") == {"container": {"image": "caddy:2"}}
    assert migrated.read_text(encoding="utf-8") == "container:\n  image: caddy:3\n"
