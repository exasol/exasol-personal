# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Launcher tests for combining presets, their dependencies and their files.

The test presets only run local commands that record which preset ran which
lifecycle function, so no cloud resources are involved.
"""

import json
import os
import shutil
import subprocess
import sys
from pathlib import Path
from subprocess import CalledProcessError, CompletedProcess
from typing import Final

import pytest

from .helpers import run_command

pytestmark = [
    pytest.mark.openspec("preset-composition"),
    pytest.mark.skipif(
        sys.platform.startswith("win"),
        reason="the recording presets run POSIX shell commands",
    ),
]

RECORDING_SCRIPT: Final = (
    Path(__file__).resolve().parents[1]
    / "fixtures"
    / "presets"
    / "composition"
    / "recording.star"
)
GIT_COMMIT_IDENTITY: Final = (
    "-c",
    "user.name=Exasol Test",
    "-c",
    "user.email=test@example.com",
)


class Composition:
    """Recording presets and a deployment directory under one temporary path."""

    def __init__(self, exasol_path: str, root: Path) -> None:
        self.exasol_path = exasol_path
        self.root = root
        self.deployment_dir = root / "deployment"
        self.log = root / "composition.log"

    def preset(
        self,
        name: str,
        manifest: str = "",
        files: dict[str, str] | None = None,
        parent: Path | None = None,
    ) -> Path:
        """Write a recording preset named by its directory."""
        directory = (parent or self.root / "presets") / name
        directory.mkdir(parents=True)
        (directory / "preset.yaml").write_text(
            f"name: {name}\ndescription: Records its lifecycle functions\n{manifest}"
        )
        shutil.copyfile(RECORDING_SCRIPT, directory / "preset.star")
        for relative, content in (files or {}).items():
            path = directory / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content)

        return directory

    def env(self) -> dict[str, str]:
        return {**os.environ, "COMPOSITION_LOG": str(self.log)}

    def run(self, *args: str) -> CompletedProcess[str]:
        return run_command(
            [
                self.exasol_path,
                *args,
                "--deployment-dir",
                str(self.deployment_dir),
            ],
            env=self.env(),
        )

    def fail(self, *args: str) -> str:
        """Run a command that must fail and return its error output."""
        with pytest.raises(CalledProcessError) as error:
            self.run(*args)

        return error.value.stderr or ""

    def install(self, *presets: Path | str) -> None:
        self.run("install", *map(str, presets), "--no-launcher-version-check")

    def init(self, *presets: Path | str) -> None:
        self.run("init", *map(str, presets), "--no-launcher-version-check")

    def records(self, step: str | None = None) -> list[str]:
        """Return the recorded entries, optionally only those of one step."""
        if not self.log.exists():
            return []
        entries = self.log.read_text().splitlines()
        if step is None:
            return entries

        return [entry for entry in entries if entry.endswith(f" {step}")]

    def recorded_presets(self) -> list[str]:
        configuration = json.loads(self.run("config", "get", "--json").stdout)

        return [preset["identity"]["preset"] for preset in configuration["presets"]]


@pytest.fixture
def composition(exasol_path: str, tmp_path: Path) -> Composition:
    return Composition(exasol_path, tmp_path)


def _dependency_on(*names: str) -> tuple[str, dict[str, str]]:
    """Return a manifest part and a resource file declaring dependencies."""
    manifest = "dependencies:\n" + "".join(f"  - {name}\n" for name in names)
    resources = "".join(
        f"{name}:\n  artifact:\n    any:\n      url: ../../dependencies/{name}\n"
        for name in names
    )

    return manifest, {"resources.yaml": resources}


def test_deploy_runs_presets_in_the_given_order(composition: Composition) -> None:
    # Given three presets
    presets = [composition.preset(name) for name in ("a", "b", "c")]

    # When they are installed in that order
    composition.install(*presets)

    # Then their deploy functions run in that order
    assert composition.records("deploy") == ["a deploy", "b deploy", "c deploy"]


def test_destroy_runs_presets_in_reverse_order(composition: Composition) -> None:
    # Given a deployment installed with three presets
    composition.install(*(composition.preset(name) for name in ("a", "b", "c")))

    # When it is destroyed
    composition.run("destroy", "--auto-approve")

    # Then their destroy functions run in reverse order
    assert composition.records("destroy") == ["c destroy", "b destroy", "a destroy"]


def test_each_step_runs_for_every_preset_before_the_next_step(
    composition: Composition,
) -> None:
    # Given two presets
    presets = [composition.preset(name) for name in ("a", "b")]

    # When they are installed
    composition.install(*presets)

    # Then both deploy functions run before either install function
    steps = [
        entry
        for entry in composition.records()
        if entry.endswith((" deploy", " install"))
    ]
    assert steps == ["a deploy", "b deploy", "a install", "b install"]


def test_preset_selected_alone_runs_with_its_default_presets(
    composition: Composition,
) -> None:
    # Given a preset whose default preset is the built-in ubuntu preset
    preset = composition.preset(
        "a",
        "defaults:\n  - ubuntu\ncompatibility:\n  provides:\n    - remote-exec\n",
    )

    # When it is installed alone
    composition.install(preset)

    # Then the default preset runs after it
    assert composition.recorded_presets() == ["a", "ubuntu"]
    # The default preset's deploy publishes a command on the node that the
    # first preset's deploy published, and its install runs on that node.
    deployment_info = json.loads(
        (composition.deployment_dir / "deployment.json").read_text()
    )
    assert deployment_info["commands"]["container"]["node"] == "n11"
    assert composition.records()[-3:] == ["a deploy", "a install", "node /bin/bash"]


def test_selected_presets_replace_the_default_presets(
    composition: Composition,
) -> None:
    # Given a preset with a default preset, and another preset
    preset = composition.preset(
        "a",
        "defaults:\n  - ubuntu\ncompatibility:\n  provides:\n    - remote-exec\n",
    )
    other = composition.preset("c")

    # When both are installed
    composition.install(preset, other)

    # Then only the selected presets run, in the given order
    assert composition.recorded_presets() == ["a", "c"]
    assert composition.records("deploy") == ["a deploy", "c deploy"]
    assert not any(entry.startswith("node ") for entry in composition.records())


def test_git_preset_with_a_subpath_is_named_by_the_subpath(
    composition: Composition,
) -> None:
    # Given a git repository tagged v1 with a preset under infra/aws
    if shutil.which("git") is None:
        pytest.skip("git is not installed")
    repository = composition.root / "repository"
    composition.preset("aws", parent=repository / "infra")
    for command in (
        ["init", "--quiet", "-b", "main"],
        ["add", "-A"],
        ["commit", "--quiet", "-m", "preset"],
        ["tag", "v1"],
    ):
        subprocess.run(
            ["git", *GIT_COMMIT_IDENTITY, *command],  # noqa: S607
            cwd=repository,
            check=True,
            capture_output=True,
        )

    # When the preset is selected by its ref and subpath
    composition.init(f"{repository}@v1#infra/aws")

    # Then it is named after the last segment of the subpath
    assert composition.recorded_presets() == ["aws"]


def test_presets_with_the_same_name_fail_init(composition: Composition) -> None:
    # Given two presets in different directories with the same name
    first = composition.preset("same", parent=composition.root / "one")
    second = composition.preset("same", parent=composition.root / "two")

    # When both are initialized
    stderr = composition.fail("init", str(first), str(second))

    # Then init fails naming the duplicate name
    assert "duplicate preset name" in stderr
    assert '"same"' in stderr


def test_destroy_runs_the_preset_copied_at_initialization(
    composition: Composition,
) -> None:
    # Given a deployment initialized from a preset location
    preset = composition.preset("a")
    composition.install(preset)

    # When the content at that location changes
    (preset / "preset.star").write_text(
        'load("@launcher", "run")\n\n'
        "def destroy(ctx):\n"
        '    fail("the changed source ran")\n'
    )
    composition.run("destroy", "--auto-approve")

    # Then destroy runs the copied content
    assert composition.records("destroy") == ["a destroy"]


def test_dependency_runs_before_its_dependent(composition: Composition) -> None:
    # Given a preset that depends on another preset
    composition.preset("a", parent=composition.root / "dependencies")
    manifest, files = _dependency_on("a")
    dependent = composition.preset("b", manifest, files)

    # When the dependent preset is installed
    composition.install(dependent)

    # Then the dependency's deploy runs before the dependent's
    assert composition.records("deploy") == ["a deploy", "b deploy"]


def test_shared_dependency_runs_once(composition: Composition) -> None:
    # Given two presets that depend on the same preset
    composition.preset("a", parent=composition.root / "dependencies")
    manifest, files = _dependency_on("a")
    first = composition.preset("b", manifest, files)
    second = composition.preset("c", manifest, files)

    # When both are installed
    composition.install(first, second)

    # Then the dependency's deploy runs once, before the first dependent's
    assert composition.records("deploy") == ["a deploy", "b deploy", "c deploy"]


def test_content_only_dependency_is_copied_without_running(
    composition: Composition,
) -> None:
    # Given a preset that depends on a directory without manifest or script
    content = composition.root / "dependencies" / "content"
    content.mkdir(parents=True)
    (content / "data.txt").write_text("data")
    manifest, files = _dependency_on("content")
    dependent = composition.preset("b", manifest, files)

    # When the preset is installed
    composition.install(dependent)

    # Then the dependency is copied, and no function runs for it
    copied = composition.deployment_dir / "presets" / "content" / "data.txt"
    assert copied.read_text() == "data"
    assert not any(entry.startswith("content ") for entry in composition.records())


def test_dependency_cycle_fails_init(composition: Composition) -> None:
    # Given two presets that depend on each other
    dependencies = composition.root / "dependencies"
    manifest, files = _dependency_on("b")
    composition.preset("a", manifest, files, parent=dependencies)
    manifest, files = _dependency_on("a")
    composition.preset("b", manifest, files, parent=dependencies)
    manifest, files = _dependency_on("a")
    dependent = composition.preset("c", manifest, files)

    # When a preset that starts the cycle is initialized
    stderr = composition.fail("init", str(dependent))

    # Then init fails naming the presets in the cycle
    assert "a -> b -> a" in stderr


def test_dependency_that_is_a_file_fails_init(composition: Composition) -> None:
    # Given a preset whose dependency resolves to a single file
    dependencies = composition.root / "dependencies"
    dependencies.mkdir()
    (dependencies / "single").write_text("not a directory")
    manifest, files = _dependency_on("single")
    dependent = composition.preset("b", manifest, files)

    # When the preset is initialized
    stderr = composition.fail("init", str(dependent))

    # Then init fails naming the dependency
    assert 'dependency "single"' in stderr


def test_later_preset_replaces_a_file(composition: Composition) -> None:
    # Given two presets that ship the same file
    first = composition.preset("a", files={"files/root/etc/motd": "from a"})
    second = composition.preset("b", files={"files/root/etc/motd": "from b"})

    # When both are installed
    composition.install(first, second)

    # Then the deployment's file has the content of the later preset
    motd = composition.deployment_dir / "files" / "root" / "etc" / "motd"
    assert motd.read_text() == "from b"


def test_file_generated_at_init_is_merged_before_deploy(
    composition: Composition,
) -> None:
    # Given a preset whose init function writes a file into its files directory
    preset = composition.preset(
        "a",
        "variables:\n  message:\n    description: Message\n"
        "    type: string\n    default: generated\n",
    )

    # When it is installed
    composition.install(preset)

    # Then its deploy function sees the file in the deployment's files directory
    assert "a sees generated" in composition.records()


def test_reconfigured_value_reaches_the_merged_files(
    composition: Composition,
) -> None:
    # Given a deployment initialized with a preset that writes a variable into
    # its files directory
    preset = composition.preset(
        "a",
        "variables:\n  message:\n    description: Message\n"
        "    type: string\n    default: first\n",
    )
    composition.init(preset)

    # When the variable is changed and the deployment is deployed
    composition.run("config", "set", "--message", "second")
    composition.run("deploy")

    # Then the deployment's files directory contains the new value
    motd = composition.deployment_dir / "files" / "root" / "etc" / "motd"
    assert motd.read_text() == "second"


def test_unique_variable_keeps_its_plain_flag(composition: Composition) -> None:
    # Given one preset that declares a variable
    preset = composition.preset(
        "aws",
        "variables:\n  cluster_size:\n    description: Nodes\n"
        "    type: number\n    default: 1\n",
    )

    # When its help is rendered
    help_text = run_command(
        [composition.exasol_path, "init", str(preset), "--help"]
    ).stdout

    # Then the flag is named after the variable alone
    assert "--cluster-size" in help_text
    assert "--aws.cluster-size" not in help_text


def test_colliding_variables_are_prefixed_by_preset_name(
    composition: Composition,
) -> None:
    # Given two presets that declare a variable with the same name
    variable = (
        "variables:\n  version:\n    description: Version\n"
        "    type: string\n    default: '0'\n"
    )
    first = composition.preset("aws", variable)
    second = composition.preset("monitoring", variable)

    # When they are installed with a value for each prefixed flag
    composition.run(
        "install",
        str(first),
        str(second),
        "--aws.version",
        "1",
        "--monitoring.version",
        "2",
        "--no-launcher-version-check",
    )

    # Then each preset's script receives the value of its own flag
    assert composition.records("version=1") == ["aws version=1"]
    assert composition.records("version=2") == ["monitoring version=2"]
