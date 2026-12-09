# Copyright 2026 Exasol AG
# SPDX-License-Identifier: MIT

import re
from pathlib import Path

import pytest

pytestmark = pytest.mark.openspec("bootstrap-asset-distribution")

REPO_ROOT = Path(__file__).resolve().parents[3]
PRESETS_DIR = REPO_ROOT / "assets" / "presets"
OBJECT_STORE_PRESETS = ("aws", "azure", "exoscale", "stackit")
CLOUD_PRESETS = (*OBJECT_STORE_PRESETS, "ionos")


def _configuration(preset: str) -> str:
    return "\n".join(
        path.read_text() for path in sorted((PRESETS_DIR / preset).glob("*.tf"))
    )


def _bootstrap_object_resource(preset: str) -> str:
    """Return the resource that stores one object per bootstrap file."""
    blocks = [
        block
        for block in _configuration(preset).split("\nresource ")
        if '"bootstrap_assets"' in block
        and "for_each = local.bootstrap_node_files_by_key" in block
    ]
    assert len(blocks) == 1, f"{preset} declares no single bootstrap object resource"

    return blocks[0]


@pytest.mark.parametrize("preset", OBJECT_STORE_PRESETS)
def test_preset_uploads_every_merged_root_file(preset: str) -> None:
    # Given / When
    configuration = _configuration(preset)
    resource = _bootstrap_object_resource(preset)

    # Then every file of the deployment's merged files/root tree is an object
    assert '"${path.module}/../../files/root"' in configuration
    assert 'fileset(local.root_files_dir, "**")' in configuration
    assert re.search(r"source\s+= each\.value\.src_path", resource)


@pytest.mark.parametrize("preset", OBJECT_STORE_PRESETS)
def test_uploaded_object_follows_file_content(preset: str) -> None:
    # Given / When
    resource = _bootstrap_object_resource(preset)

    # Then the object carries a digest of its source file
    assert re.search(r"(filemd5|filesha256)\(each\.value\.src_path\)", resource)


@pytest.mark.parametrize("preset", OBJECT_STORE_PRESETS)
def test_cloud_init_fetches_root_files_from_https_uris(preset: str) -> None:
    # Given / When
    cloud_init = (PRESETS_DIR / preset / "cloudinit.tf").read_text()

    # Then each root file is written from an HTTPS source URI
    assert re.search(r"source = \{\s*uri\s*=", cloud_init)
    assert "dest_path" in cloud_init
    configuration = _configuration(preset)
    assert "https://" in cloud_init or "https_only        = true" in configuration


def test_aws_and_azure_bootstrap_storage_is_private() -> None:
    # Given / When
    aws = _configuration("aws")
    azure = _configuration("azure")

    # Then the stores block public access and grant reads only to the deployment
    assert "block_public_policy     = true" in aws
    assert '"aws:sourceVpce" = aws_vpc_endpoint.s3_gateway.id' in aws
    assert 'container_access_type = "private"' in azure
    assert 'data "azurerm_storage_account_sas" "bootstrap_assets"' in azure


def test_stackit_bootstrap_storage_is_scoped_to_server_addresses() -> None:
    # Given / When
    stackit = _configuration("stackit")

    # Then the bucket is private, readable from the servers' addresses, and
    # managed through an S3-compatible provider
    assert 'acl           = "private"' in stackit
    assert '"aws:SourceIp" = local.bootstrap_source_cidrs' in stackit
    assert 'resource "minio_s3_object" "bootstrap_assets"' in stackit


def test_exoscale_bootstrap_objects_use_https_sos_urls() -> None:
    # Given / When
    cloud_init = (PRESETS_DIR / "exoscale" / "cloudinit.tf").read_text()
    readme = (PRESETS_DIR / "exoscale" / "README.md").read_text()

    # Then the objects are fetched from HTTPS SOS URLs and the README states
    # that SOS access has no private isolation
    assert re.search(r'uri = "https://[^"]*\.sos-', cloud_init)
    assert "no private network isolation for object storage" in readme


@pytest.mark.parametrize("preset", CLOUD_PRESETS)
def test_cloud_init_embeds_cloudconf_and_launcher_metadata(preset: str) -> None:
    # Given / When
    cloud_init = (PRESETS_DIR / preset / "cloudinit.tf").read_text()

    # Then the cloudconf parts and launcher metadata are embedded in cloud-init
    assert '"${path.module}/../../files/cloudconf"' in cloud_init
    assert 'file("${local.cloudconf_dir}/${part.value}")' in cloud_init
    assert "content     = jsonencode(local.infrastructure_payload)" in cloud_init
    assert "jsonencode(local.node_payload_by_name[each.key])" in cloud_init
