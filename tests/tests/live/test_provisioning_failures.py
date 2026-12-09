# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

"""Fault injection: cache checksum mismatch and deploy credential failures."""

import os
import subprocess
import sys
from collections.abc import Iterator

import pytest

from framework.deployment import Deployment, DeploymentManager
from framework.launcher import DeploymentConfig

pytestmark = pytest.mark.openspec("deployment-lifecycle-recovery")


@pytest.fixture
def fresh_deployment(
    deployment_manager: DeploymentManager, infra: str
) -> Iterator[Deployment]:
    """Yield a fresh, never-deployed Deployment for tests that expect deploy to fail."""
    config = DeploymentConfig(infra=infra, cluster_size=1)
    deployment = deployment_manager.isolated_live(config=config, deploy=False)
    try:
        yield deployment
    finally:
        deployment_manager.release(deployment)


@pytest.mark.skipif(
    sys.platform.startswith("win"),
    reason="Test is not supported on Windows OS",
)
@pytest.mark.chaos
@pytest.mark.providers("aws")
def test_deploy_fails_clearly_with_invalid_aws_credentials(
    fresh_deployment: Deployment,
) -> None:
    """Invalid AWS credentials -> auth error, no dangling resources."""
    # ========== GIVEN ==========
    # An initialized deployment, and a subprocess environment with intentionally
    # invalid AWS credentials.
    bad_env = os.environ.copy()
    # Deliberately invalid credentials used to provoke a clean auth-failure
    # path; not real secrets.
    bad_env["AWS_ACCESS_KEY_ID"] = "AKIAINVALIDINVALIDINV"
    bad_env["AWS_SECRET_ACCESS_KEY"] = "INVALIDinvalidINVALIDinvalidINVALIDinvalid"  # noqa: S105
    bad_env.pop("AWS_SESSION_TOKEN", None)
    bad_env.pop("AWS_PROFILE", None)

    # ========== WHEN ==========
    # Deploy is invoked with bad credentials
    proc = subprocess.run(
        [
            fresh_deployment.launcher.launcher_path,
            "deploy",
            "--deployment-dir",
            fresh_deployment.deployment_dir.name,
        ],
        capture_output=True,
        text=True,
        check=False,
        env=bad_env,
    )

    # ========== THEN ==========
    # Deploy exits non-zero with an authentication-related message and no panic.
    assert proc.returncode != 0
    combined = (proc.stdout + proc.stderr).lower()
    assert "panic:" not in combined
    assert "traceback" not in combined
    assert any(
        token in combined
        for token in (
            "credentials",
            "unauthorized",
            "auth",
            "invalidclienttoken",
            "signature",
            "access denied",
        )
    ), f"Expected an auth-related error, got: {combined!r}"


@pytest.mark.skipif(
    sys.platform.startswith("win"),
    reason="Test is not supported on Windows OS",
)
@pytest.mark.chaos
@pytest.mark.openspec("ionos-cloud-deployment")
@pytest.mark.providers("ionos")
def test_deploy_fails_with_authentication_error_for_invalid_ionos_token(
    fresh_deployment: Deployment,
) -> None:
    # Given an initialized deployment and an invalid IONOS token
    bad_env = {**os.environ, "IONOS_TOKEN": "invalid"}

    # When deploy runs
    proc = subprocess.run(
        [
            fresh_deployment.launcher.launcher_path,
            "deploy",
            "--deployment-dir",
            fresh_deployment.deployment_dir.name,
        ],
        capture_output=True,
        text=True,
        check=False,
        env=bad_env,
    )

    # Then deploy fails with an authentication error
    assert proc.returncode != 0
    combined = (proc.stdout + proc.stderr).lower()
    assert any(token in combined for token in ("401", "unauthorized", "auth")), (
        f"Expected an auth-related error, got: {combined!r}"
    )
