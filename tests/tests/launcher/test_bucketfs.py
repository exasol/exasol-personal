# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""BucketFS file commands against saved deployments, without a running database."""

import json
import subprocess
import zipfile
from pathlib import Path
from typing import Final

import pytest

from .helpers import record_running_local_deployment, run_command

pytestmark = pytest.mark.openspec("bucketfs-file-management")

DEFAULT_BUCKET: Final = Path("bucketfs/bfsdefault/default")


@pytest.fixture
def saved_local(exasol_path: str, tmp_path: Path) -> Path:
    """Return a local deployment recorded as running, with its data directory."""
    deployment = tmp_path / "deployment"
    run_command(
        [
            exasol_path,
            "init",
            "local",
            "--deployment-dir",
            str(deployment),
            "--no-launcher-version-check",
        ]
    )
    record_running_local_deployment(deployment, db_port=8563)
    (deployment / "local/runtime/exa/bucketfs/bfsdefault").mkdir(parents=True)

    return deployment


def _data_dir(deployment: Path) -> Path:
    return deployment / "local/runtime/exa"


def _bucketfs(
    exasol_path: str, deployment: Path, *args: str
) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [exasol_path, "files", *args, "--deployment-dir", str(deployment)],
        capture_output=True,
        text=True,
        encoding="utf-8",
        check=False,
    )


def _set_workflow_state(deployment: Path, state: str) -> None:
    state_file = deployment / ".exasolLauncherState.json"
    saved = json.loads(state_file.read_text())
    saved["currentWorkflowState"] = {state: {}}
    state_file.write_text(json.dumps(saved))


def test_upload_list_download_and_delete_round_trip(
    exasol_path: str, saved_local: Path, tmp_path: Path
) -> None:
    # Given a local file
    source = tmp_path / "adapter.jar"
    source.write_bytes(b"jar-content")

    # When it is uploaded below a directory
    upload = _bucketfs(exasol_path, saved_local, "upload", str(source), "vs/")

    # Then stdout names the in-database path and the file is in the bucket
    assert upload.returncode == 0, upload.stderr
    assert upload.stdout.strip() == "/buckets/bfsdefault/default/vs/adapter.jar"
    stored = _data_dir(saved_local) / DEFAULT_BUCKET / "vs/adapter.jar"
    assert stored.read_bytes() == b"jar-content"

    # When the bucket is listed
    listing = _bucketfs(exasol_path, saved_local, "ls")

    # Then the file is listed by its bucket-relative path
    assert listing.returncode == 0, listing.stderr
    assert listing.stdout.splitlines() == ["vs/adapter.jar"]

    # When it is downloaded over an existing regular file
    target = tmp_path / "copy.jar"
    target.write_bytes(b"previous-content")
    download = _bucketfs(
        exasol_path,
        saved_local,
        "download",
        "/buckets/bfsdefault/default/vs/adapter.jar",
        str(target),
    )

    # Then the content is identical
    assert download.returncode == 0, download.stderr
    assert target.read_bytes() == b"jar-content"

    # When it is deleted
    remove = _bucketfs(exasol_path, saved_local, "rm", "vs/adapter.jar")

    # Then it is no longer listed
    assert remove.returncode == 0, remove.stderr
    assert _bucketfs(exasol_path, saved_local, "ls").stdout.strip() == ""


def test_upload_replaces_an_existing_file(
    exasol_path: str, saved_local: Path, tmp_path: Path
) -> None:
    # Given an uploaded file
    source = tmp_path / "a.txt"
    source.write_text("old")
    _bucketfs(exasol_path, saved_local, "upload", str(source))

    # When new content is uploaded to the same path
    source.write_text("new")
    result = _bucketfs(exasol_path, saved_local, "upload", str(source))

    # Then the bucket holds the new content
    assert result.returncode == 0, result.stderr
    assert (_data_dir(saved_local) / DEFAULT_BUCKET / "a.txt").read_text() == "new"


def test_archive_replacement_approval_and_removal(
    exasol_path: str, saved_local: Path, tmp_path: Path
) -> None:
    # Given unrelated files in the local archive's extraction directory
    bucket = "bfsdefault/libs"
    directory = _data_dir(saved_local) / "bucketfs" / bucket / "lib files"
    directory.mkdir(parents=True)
    (directory / "previous.txt").write_text("keep")
    source = tmp_path / "lib files.zip"
    with zipfile.ZipFile(source, "w") as archive:
        archive.writestr("new.txt", "new")
        archive.writestr("replaced.txt", "same bytes")

    # When a non-interactive upload would replace that directory
    args = ("upload", str(source), "--bucket", bucket)
    rejected = _bucketfs(exasol_path, saved_local, *args)

    # Then the CLI reports the refusal and the retry command on stderr
    assert rejected.returncode != 0
    assert rejected.stdout == ""
    error, guidance = rejected.stderr.split("To proceed, run:", maxsplit=1)
    assert f"/buckets/{bucket}/lib files/" in error
    assert "requires approval" in error
    assert "exasol files upload" in guidance
    assert "--auto-approve" in guidance
    assert f"--bucket {bucket}" in guidance
    assert "--deployment-dir" in guidance
    assert str(saved_local) in guidance
    assert (directory / "previous.txt").read_text() == "keep"
    assert not (directory.parent / source.name).exists()

    # When the user explicitly approves the replacement
    uploaded = _bucketfs(exasol_path, saved_local, *args, "--auto-approve")

    # Then the new extraction replaces the old directory
    assert uploaded.returncode == 0, uploaded.stderr
    assert (directory / "new.txt").read_text() == "new"
    assert not (directory / "previous.txt").exists()

    # When a user uploads a file beside the extraction and replaces a member
    for name, content in (("note.txt", "keep"), ("replaced.txt", "same bytes")):
        separate = tmp_path / name
        separate.write_text(content)
        result = _bucketfs(
            exasol_path,
            saved_local,
            "upload",
            str(separate),
            "lib files/",
            "--bucket",
            bucket,
        )
        assert result.returncode == 0, result.stderr

    removed = _bucketfs(exasol_path, saved_local, "rm", source.name, "--bucket", bucket)

    # Then only the archive and files still belonging to it are removed
    assert removed.returncode == 0, removed.stderr
    assert not (directory.parent / source.name).exists()
    assert not (directory / "new.txt").exists()
    assert (directory / "note.txt").read_text() == "keep"
    assert (directory / "replaced.txt").read_text() == "same bytes"


def test_list_includes_files_inside_an_archive_directory(
    exasol_path: str, saved_local: Path, tmp_path: Path
) -> None:
    # Given an extracted archive and a file uploaded directly beside its member
    source = tmp_path / "lib.zip"
    with zipfile.ZipFile(source, "w") as archive:
        archive.writestr("member.txt", "from the archive")
    uploaded = _bucketfs(exasol_path, saved_local, "upload", str(source), "assets/")
    assert uploaded.returncode == 0, uploaded.stderr

    note = tmp_path / "note.txt"
    note.write_text("uploaded separately")
    uploaded = _bucketfs(exasol_path, saved_local, "upload", str(note), "assets/lib/")
    assert uploaded.returncode == 0, uploaded.stderr

    # When the bucket is listed at the extraction directory and at an exact path
    below_archive = _bucketfs(exasol_path, saved_local, "ls", "--json", "assets/lib")
    exact = _bucketfs(exasol_path, saved_local, "ls", "assets/lib/note.txt")

    # Then both files appear under the archive directory and exact path lookup works
    assert below_archive.returncode == 0, below_archive.stderr
    assert json.loads(below_archive.stdout) == [
        {"path": "assets/lib/member.txt"},
        {"path": "assets/lib/note.txt"},
    ]
    assert exact.returncode == 0, exact.stderr
    assert exact.stdout.splitlines() == ["assets/lib/note.txt"]


def test_upload_to_another_local_bucket(
    exasol_path: str, saved_local: Path, tmp_path: Path
) -> None:
    # Given
    source = tmp_path / "x.jar"
    source.write_text("x")

    # When
    result = _bucketfs(
        exasol_path,
        saved_local,
        "upload",
        str(source),
        "--bucket",
        "bfsdefault/libs",
    )

    # Then
    assert result.returncode == 0, result.stderr
    assert result.stdout.strip() == "/buckets/bfsdefault/libs/x.jar"
    assert (_data_dir(saved_local) / "bucketfs/bfsdefault/libs/x.jar").exists()


def test_list_filters_by_prefix_and_reports_json(
    exasol_path: str, saved_local: Path
) -> None:
    # Given files in two directories with a shared name prefix
    bucket = _data_dir(saved_local) / DEFAULT_BUCKET
    for path in ("vs/a.jar", "vs2/b.jar", "c.txt"):
        (bucket / path).parent.mkdir(parents=True, exist_ok=True)
        (bucket / path).write_text(path)

    # When a directory is listed as JSON from within the deployment
    result = subprocess.run(
        [str(Path(exasol_path).resolve()), "files", "ls", "vs", "--json"],
        cwd=saved_local,
        capture_output=True,
        text=True,
        encoding="utf-8",
        check=False,
    )

    # Then stdout is JSON and the deployment context is on stderr
    assert result.returncode == 0, result.stderr
    assert json.loads(result.stdout) == [{"path": "vs/a.jar"}]
    assert "Using deployment in current directory:" in result.stderr


def test_empty_listing(exasol_path: str, saved_local: Path) -> None:
    # When an empty bucket is listed in text and JSON form
    text = _bucketfs(exasol_path, saved_local, "ls")
    encoded = _bucketfs(exasol_path, saved_local, "ls", "--json")

    # Then text output is empty and JSON output is an empty array
    assert text.returncode == 0, text.stderr
    assert text.stdout.strip() == ""
    assert json.loads(encoded.stdout) == []


def test_system_files_are_hidden_and_protected(
    exasol_path: str, saved_local: Path
) -> None:
    # Given a file below a database-managed directory
    system_file = _data_dir(saved_local) / DEFAULT_BUCKET / "EXASolution-2026/x"
    system_file.parent.mkdir(parents=True)
    system_file.write_text("x")

    # When the bucket is listed with and without --all
    hidden = _bucketfs(exasol_path, saved_local, "ls")
    shown = _bucketfs(exasol_path, saved_local, "ls", "--all")

    # Then the file is listed only with --all
    assert "EXASolution-2026/x" not in hidden.stdout
    assert shown.stdout.splitlines() == ["EXASolution-2026/x"]

    # When it is deleted
    remove = _bucketfs(exasol_path, saved_local, "rm", "EXASolution-2026/x")

    # Then the command refuses and the file remains
    assert remove.returncode != 0
    assert "the database manages this path" in remove.stderr
    assert system_file.exists()


@pytest.mark.parametrize("path", ["../x.jar", "a/../../x.jar", "/x.jar", "a//b.jar"])
def test_paths_leaving_the_bucket_are_rejected(
    exasol_path: str, saved_local: Path, tmp_path: Path, path: str
) -> None:
    # Given
    source = tmp_path / "x.jar"
    source.write_text("x")

    # When
    result = _bucketfs(exasol_path, saved_local, "upload", str(source), path)

    # Then
    assert result.returncode != 0
    assert "invalid bucket path" in result.stderr
    assert not (_data_dir(saved_local) / "bucketfs/x.jar").exists()
    assert not (_data_dir(saved_local) / "x.jar").exists()


def test_in_database_path_contradicting_the_bucket_option_is_rejected(
    exasol_path: str, saved_local: Path
) -> None:
    # When
    result = _bucketfs(
        exasol_path,
        saved_local,
        "rm",
        "/buckets/bfsdefault/default/a.jar",
        "--bucket",
        "bfsdefault/other",
    )

    # Then
    assert result.returncode != 0
    assert "--bucket selects bfsdefault/other" in result.stderr


def test_missing_files_are_reported(
    exasol_path: str, saved_local: Path, tmp_path: Path
) -> None:
    # When a missing bucket file is downloaded or deleted
    target = tmp_path / "missing.txt"
    download = _bucketfs(
        exasol_path, saved_local, "download", "missing.txt", str(target)
    )
    remove = _bucketfs(exasol_path, saved_local, "rm", "missing.txt")

    # Then both fail naming the path, and no local file is created
    for result in (download, remove):
        assert result.returncode != 0
        assert (
            "missing.txt does not exist in bucket bfsdefault/default" in result.stderr
        )
    assert not target.exists()


def test_upload_of_a_missing_local_file_is_rejected(
    exasol_path: str, saved_local: Path, tmp_path: Path
) -> None:
    # When
    source = tmp_path / "missing.jar"
    result = _bucketfs(exasol_path, saved_local, "upload", str(source))

    # Then
    assert result.returncode != 0
    assert str(source) in result.stderr
    assert _bucketfs(exasol_path, saved_local, "ls").stdout.strip() == ""


def test_stopped_local_deployment_is_accessible(
    exasol_path: str, saved_local: Path, tmp_path: Path
) -> None:
    # Given a stopped local deployment
    _set_workflow_state(saved_local, "stopped")
    source = tmp_path / "a.txt"
    source.write_text("a")

    # When a file is uploaded
    result = _bucketfs(exasol_path, saved_local, "upload", str(source))

    # Then
    assert result.returncode == 0, result.stderr
    assert (_data_dir(saved_local) / DEFAULT_BUCKET / "a.txt").exists()


def test_deployment_that_was_never_deployed_is_refused(
    exasol_path: str, tmp_path: Path
) -> None:
    # Given an initialized deployment that was never deployed
    deployment = tmp_path / "deployment"
    run_command(
        [
            exasol_path,
            "init",
            "local",
            "--deployment-dir",
            str(deployment),
            "--no-launcher-version-check",
        ]
    )

    # When
    result = _bucketfs(exasol_path, deployment, "ls")

    # Then
    assert result.returncode != 0
    assert "run `exasol deploy` first" in result.stderr


@pytest.mark.parametrize("selector", ["default", "bfsdefault/", "a/b/c"])
def test_malformed_bucket_option_is_rejected(
    exasol_path: str, saved_local: Path, selector: str
) -> None:
    # When
    result = _bucketfs(exasol_path, saved_local, "ls", "--bucket", selector)

    # Then
    assert result.returncode != 0
    assert "use <service>/<bucket>" in result.stderr


@pytest.fixture
def saved_cloud(exasol_path: str, tmp_path: Path) -> Path:
    """Return a cloud deployment recorded as running at an unresolvable address."""
    deployment = tmp_path / "cloud"
    run_command(
        [
            exasol_path,
            "init",
            "aws",
            "--deployment-dir",
            str(deployment),
            "--no-launcher-version-check",
        ]
    )
    _set_workflow_state(deployment, "running")
    (deployment / "deployment.json").write_text(
        json.dumps(
            {
                "backend": "tofu",
                "connection": {
                    "host": "bucketfs.invalid",
                    "dbPort": 8563,
                    "certFingerprint": "AB" * 32,
                },
            }
        )
    )
    (deployment / "secrets.json").write_text(json.dumps({"dbPassword": "example"}))

    return deployment


def test_cloud_bucket_without_stored_credentials_is_refused(
    exasol_path: str, saved_cloud: Path
) -> None:
    # When a bucket is listed whose credentials secrets.json does not hold
    result = _bucketfs(exasol_path, saved_cloud, "ls")

    # Then the command fails before contacting the deployment
    assert result.returncode != 0
    assert "bucket bfsdefault/default: no credentials" in result.stderr
    assert "bucketfs.invalid" not in result.stderr


def test_stopped_cloud_deployment_is_refused(
    exasol_path: str, saved_cloud: Path
) -> None:
    # Given a stopped cloud deployment
    _set_workflow_state(saved_cloud, "stopped")

    # When
    result = _bucketfs(exasol_path, saved_cloud, "ls")

    # Then
    assert result.returncode != 0
    assert "run `exasol start` first" in result.stderr


def test_fs_alias_runs_the_files_command(
    exasol_path: str, saved_local: Path, tmp_path: Path
) -> None:
    # Given a local file
    source = tmp_path / "a.txt"
    source.write_text("a")

    # When it is uploaded through the fs alias
    result = subprocess.run(
        [
            exasol_path,
            "fs",
            "upload",
            str(source),
            "--deployment-dir",
            str(saved_local),
        ],
        capture_output=True,
        text=True,
        encoding="utf-8",
        check=False,
    )

    # Then the file is in the default bucket
    assert result.returncode == 0, result.stderr
    assert (_data_dir(saved_local) / DEFAULT_BUCKET / "a.txt").read_text() == "a"
