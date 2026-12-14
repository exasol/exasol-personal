# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Tests of the test infrastructure that live runs rely on, not of the product."""

import sys
from pathlib import Path
from subprocess import run
from textwrap import dedent


def test_xdist_loadgroup_runs_each_group_on_one_worker(tmp_path: Path) -> None:
    # Given
    group_size = 4
    (tmp_path / "pytest.ini").write_text("[pytest]\n")
    (tmp_path / "test_grouped.py").write_text(
        dedent(
            f"""
            import os
            from pathlib import Path

            import pytest

            @pytest.mark.xdist_group(name="local-live")
            @pytest.mark.parametrize("index", range({group_size}))
            def test_grouped(index):
                worker = os.environ["PYTEST_XDIST_WORKER"]
                Path(f"worker-{{index}}.txt").write_text(worker)
            """
        )
    )

    # When
    result = run(
        [
            sys.executable,
            "-m",
            "pytest",
            "-n",
            "2",
            "--dist",
            "loadgroup",
            "-p",
            "no:cacheprovider",
            "test_grouped.py",
        ],
        cwd=tmp_path,
        capture_output=True,
        text=True,
        check=False,
        timeout=120,
    )

    # Then
    assert result.returncode == 0, result.stdout + result.stderr
    workers = [path.read_text() for path in tmp_path.glob("worker-*.txt")]
    assert len(workers) == group_size
    assert len(set(workers)) == 1, f"group spread across workers: {workers}"
