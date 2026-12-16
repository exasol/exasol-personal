# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""BucketFS file commands against real deployments, checked through UDFs."""

import io
import json
import tarfile
import textwrap
import time
import uuid
import zipfile
from collections.abc import Iterator
from pathlib import Path
from subprocess import CompletedProcess
from typing import Final

import pytest

from framework.deployment import Deployment, DeploymentManager

pytestmark = pytest.mark.openspec("bucketfs-file-management")

SCHEMA: Final = "BUCKETFS_FILES_TEST"
MISSING: Final = "MISSING-FILE"
VISIBILITY_TIMEOUT_SECONDS: Final = 60


@pytest.fixture(scope="module")
def local_bucketfs_deployment(
    deployment_manager: DeploymentManager,
) -> Iterator[Deployment]:
    deployment = deployment_manager.local()
    try:
        deployment.launcher.run_command(
            "slc",
            deployment.deployment_dir.name,
            "install",
            "python3",
            "--auto-approve",
        )
        yield deployment
    finally:
        deployment_manager.release(deployment)


def _bucketfs(deployment: Deployment, *args: str) -> CompletedProcess[str]:
    return deployment.launcher.run_command(
        "files", deployment.deployment_dir.name, *args, capture_output=True
    )


def _read_through_udf(deployment: Deployment, path: str) -> str:
    """Return the connect output of a UDF reading the file at an in-database path."""
    script = textwrap.dedent(
        f"""\
        CREATE SCHEMA IF NOT EXISTS {SCHEMA};
        OPEN SCHEMA {SCHEMA};
        CREATE OR REPLACE PYTHON3 SCALAR SCRIPT read_file(p VARCHAR(2000))
        RETURNS VARCHAR(2000) AS
        def run(ctx):
            try:
                with open(ctx.p) as f:
                    return f.read()
            except OSError:
                return '{MISSING}'
        /
        SELECT read_file('{path}');
        """
    )
    return deployment.connect(input=script, capture_output=True).stdout


def _wait_until_udf_reads(deployment: Deployment, path: str, expected: str) -> None:
    """Poll until a UDF reads the expected content; new buckets appear with a delay."""
    deadline = time.monotonic() + VISIBILITY_TIMEOUT_SECONDS
    while True:
        output = _read_through_udf(deployment, path)
        if expected in output:
            return
        if time.monotonic() > deadline:
            pytest.fail(f"UDF did not read {expected!r} at {path}: {output}")
        time.sleep(2)


@pytest.mark.providers("local")
@pytest.mark.platform("linux-amd64", "macos-arm64", "windows-amd64")
def test_local_upload_is_readable_by_udfs_and_round_trips(
    local_bucketfs_deployment: Deployment, tmp_path: Path
) -> None:
    # Given a local file with unique content
    marker = f"bucketfs-{uuid.uuid4().hex}"
    source = tmp_path / "marker.txt"
    source.write_text(marker)

    # When it is uploaded
    upload = _bucketfs(local_bucketfs_deployment, "upload", str(source), "live/")
    path = upload.stdout.strip()

    # Then a UDF reads it at the printed path
    assert path == "/buckets/bfsdefault/default/live/marker.txt"
    _wait_until_udf_reads(local_bucketfs_deployment, path, marker)

    # When it is downloaded
    target = tmp_path / "copy.txt"
    _bucketfs(local_bucketfs_deployment, "download", path, str(target))

    # Then the content is identical
    assert target.read_text() == marker

    # When it is deleted
    _bucketfs(local_bucketfs_deployment, "rm", path)

    # Then UDFs no longer find it
    _wait_until_udf_reads(local_bucketfs_deployment, path, MISSING)


@pytest.mark.providers("local")
@pytest.mark.platform("linux-amd64", "macos-arm64", "windows-amd64")
def test_local_upload_while_stopped_is_readable_after_start(
    local_bucketfs_deployment: Deployment, tmp_path: Path
) -> None:
    # Given a stopped local deployment
    marker = f"bucketfs-{uuid.uuid4().hex}"
    source = tmp_path / "stopped.txt"
    source.write_text(marker)
    local_bucketfs_deployment.stop()

    try:
        # When a file is uploaded to a new bucket
        upload = _bucketfs(
            local_bucketfs_deployment,
            "upload",
            str(source),
            "--bucket",
            "bfsdefault/stopped",
        )
    finally:
        local_bucketfs_deployment.start()

    # Then a UDF reads it after the start
    path = upload.stdout.strip()
    assert path == "/buckets/bfsdefault/stopped/stopped.txt"
    _wait_until_udf_reads(local_bucketfs_deployment, path, marker)


def _write_tar_gz(target: Path, members: dict[str, str]) -> None:
    with tarfile.open(target, "w:gz") as archive:
        for name, content in members.items():
            data = content.encode()
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = 0o644
            archive.addfile(info, io.BytesIO(data))


@pytest.mark.providers("local")
@pytest.mark.platform("linux-amd64", "macos-arm64", "windows-amd64")
def test_local_archive_members_are_readable_by_udfs(
    local_bucketfs_deployment: Deployment, tmp_path: Path
) -> None:
    # Given an archive with a member holding unique content
    marker = f"bucketfs-{uuid.uuid4().hex}"
    archive = tmp_path / "lib.tar.gz"
    _write_tar_gz(archive, {"inner/a.txt": marker})

    # When it is uploaded
    _bucketfs(local_bucketfs_deployment, "upload", str(archive), "archives/")

    # Then a UDF reads the member below the archive's base name
    member = "/buckets/bfsdefault/default/archives/lib/inner/a.txt"
    _wait_until_udf_reads(local_bucketfs_deployment, member, marker)

    # And the listing shows both the archive and the extracted member
    listing = _bucketfs(local_bucketfs_deployment, "ls", "archives")
    assert listing.stdout.splitlines() == [
        "archives/lib.tar.gz",
        "archives/lib/inner/a.txt",
    ]

    # When the archive is deleted
    _bucketfs(local_bucketfs_deployment, "rm", "archives/lib.tar.gz", "--auto-approve")

    # Then UDFs no longer find the member
    _wait_until_udf_reads(local_bucketfs_deployment, member, MISSING)


@pytest.mark.providers("aws", "azure", "exoscale")
def test_cloud_files_and_archive_members_are_readable_by_udfs(
    reusable_live_deployment: Deployment, tmp_path: Path
) -> None:
    # Given a file and an archive with unique content
    marker = f"bucketfs-{uuid.uuid4().hex}"
    directory = f"bucketfs-test-{uuid.uuid4().hex}"
    source = tmp_path / "marker.txt"
    source.write_text(marker)
    archive = tmp_path / "lib.zip"
    with zipfile.ZipFile(archive, "w") as zipped:
        zipped.writestr("inner/a.txt", marker)

    # When both are uploaded
    path = _bucketfs(
        reusable_live_deployment, "upload", str(source), f"{directory}/"
    ).stdout.strip()
    _bucketfs(reusable_live_deployment, "upload", str(archive), f"{directory}/")

    try:
        # Then UDFs read the file and the archive member
        assert path == f"/buckets/bfsdefault/default/{directory}/marker.txt"
        _wait_until_udf_reads(reusable_live_deployment, path, marker)
        member = f"/buckets/bfsdefault/default/{directory}/lib/inner/a.txt"
        _wait_until_udf_reads(reusable_live_deployment, member, marker)

        # And the listing shows the uploaded files only
        listing = _bucketfs(reusable_live_deployment, "ls", directory, "--json")
        assert json.loads(listing.stdout) == [
            {"path": f"{directory}/lib.zip"},
            {"path": f"{directory}/marker.txt"},
        ]

        # When the file is downloaded
        target = tmp_path / "copy.txt"
        _bucketfs(reusable_live_deployment, "download", path, str(target))

        # Then the content is identical
        assert target.read_text() == marker
    finally:
        # When both are deleted
        _bucketfs(reusable_live_deployment, "rm", path)
        _bucketfs(reusable_live_deployment, "rm", f"{directory}/lib.zip")

    # Then they are no longer listed
    listing = _bucketfs(reusable_live_deployment, "ls", directory)
    assert listing.stdout.strip() == ""
