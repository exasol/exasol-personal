# Exoscale deployment-test integration

Use this guide with the [shared GitHub setup and maintenance tasks](../ci.md#cloud-deployment-test-environments).
CI uses an Exoscale IAM API key and secret for provisioning and cleanup, including SOS object storage.

## Set up Exoscale

1. Select the intended Exoscale organization and confirm billing and compute, block storage,
   VPC, and SOS quotas in the deployment zone. Use a CI-specific role and key so access can be
   replaced independently of a developer's credentials.
2. With organization IAM administration access, create a role using the
   [preset's IAM setup](../../assets/infrastructure/exoscale/README.md#iam-role-and-api-key) and its
   linked policy examples. The role needs `compute`, `networking`, `sos`, and `iam` service access:
   the preset creates networking, storage, and per-deployment archive credentials as well as VMs.
   Use the documented CLI/API procedure for a restricted role because the portal role editor
   does not expose the `networking` service.
3. In **IAM → API Keys**, create an API key bound to that role, or use the CLI command in the
   preset guide. Give the key a descriptive CI name and copy both the key and secret immediately;
   the secret is shown only once. See [Exoscale's IAM quick start](https://community.exoscale.com/product/iam/quick-start/).
4. Ensure the role permits cleanup discovery and deletion, including leftover VPCs, volumes,
   security groups, SSH keys, SOS buckets, and deployment IAM roles and keys. Validate any custom
   restrictions against the cleanup tool as well as provisioning.

## Configure GitHub

Create both secrets under **Settings → Environments → deployment-tests → Environment secrets**,
so only jobs using that environment can receive them.

| Setting | Type | Value |
| --- | --- | --- |
| `EXOSCALE_API_KEY` | Environment secret | API key ID from creation or the IAM key listing |
| `EXOSCALE_API_SECRET` | Environment secret | API secret copied at creation; replace the key if lost |

The deployment workflow also maps these credentials to the AWS environment variables used by the
preset's S3-compatible SOS provider. Do not create a separate AWS IAM key for Exoscale.
There is no Exoscale zone Actions variable consumed by the current workflow; deployment uses the
preset's default zone. See [Exoscale user setup](../../user-docs/content/cloud/exoscale.md) for
deployment defaults and zone selection when running locally.

## Verify and troubleshoot

Follow [verification](../ci.md#verification-and-maintenance) with `suite=smoke` and
`os=macos-latest`, which currently selects only Exoscale cloud tests. Confirm that SOS provisioning
and teardown pass as well as compute, then check the Exoscale part of nightly cleanup.

A `403 Forbidden by role policy for networking` indicates a missing service permission, even if
the key can create instances. SOS authorization failures require checking the same key's storage
permissions and workflow credential mapping. Check the effective GitHub secret scopes if a newly
issued key still fails authentication.

## Exoscale maintenance

Follow the [shared schedule](../ci.md#verification-and-maintenance) and your organization's key
rotation policy. Record any configured expiry and rotate before it. Create a replacement key,
update both GitHub secrets while runs are idle, verify deployment and cleanup, then revoke the old
key in Exoscale. Changing or deleting GitHub secrets does not revoke the provider key.

Periodically discover leftovers without an age filter: the cleanup tool cannot determine the age
of deployments revealed only by security groups, SSH keys, or IAM resources, so its age-filtered
nightly sweep can leave those behind. Review the [cleanup tool's Exoscale limitations](../../tools/cleanup/README.md)
before deleting them. Retain the old organization's access until its resources are accounted for
when moving CI to another organization.
