# STACKIT deployment-test integration status

STACKIT has a cloud preset, but live deployment tests are currently omitted because its deployment
path is not working correctly. The deployment workflow has no STACKIT credential bootstrap, and
nightly cleanup does not select STACKIT. Adding credentials alone will not enable a working CI lane.
See the [current deployment plan](../../.github/workflows/tests-deployment.yml).

## Prepare a test project

1. Choose a disposable STACKIT project with billing and sufficient compute, networking, storage,
   and public IP quotas. Record the project UUID, CI owner, and backup administrator as described
   in the [shared setup](../ci.md#shared-github-setup).
2. Follow the [STACKIT service account setup](../../user-docs/content/cloud/stackit.md#configure-a-service-account)
   to create a dedicated service account, grant it project access, and download a service account
   key JSON file. Record the service account email, key ID, and any expiry. The current documented
   starting role is **Editor**; review the necessary permissions before enabling CI.
3. For local investigation, follow the linked user guide to set `STACKIT_SERVICE_ACCOUNT_KEY_PATH`
   to the downloaded file and provide the project UUID to the launcher. The path is configuration;
   the JSON contents contain the private credential. Keep the file and generated deployment state
   out of Git and logs.

## Requirements before enabling CI

There are no STACKIT GitHub secret or variable names consumed by the current workflows. A future
integration must define and document them, securely materialize the JSON key on the runner, set
`STACKIT_SERVICE_ACCOUNT_KEY_PATH`, supply the project UUID to the tests, and remove the temporary
credential file even when a run fails. Store any future CI credential only as a secret of the
protected `deployment-tests` environment, and declare that environment on every consuming job,
as described in the [shared setup](../ci.md#shared-github-setup).

Repair and verify the deployment path, add an explicit cloud-plan row and test configuration, and
prove provisioning, smoke tests, and teardown. Configure orphan cleanup separately with the project
and region: the [cleanup tool](../../tools/cleanup/README.md) supports STACKIT but the nightly workflow
does not currently invoke it. Review its authentication requirements before wiring it into CI.

## STACKIT maintenance

For any existing test project, follow the [shared maintenance schedule](../ci.md#verification-and-maintenance)
and manually review leftover resources and costs while automatic cleanup is absent. Rotate service
account keys before any configured expiry and according to organization policy: install and verify
a replacement, then revoke the old key at STACKIT. See
[STACKIT's service account key guidance](https://docs.stackit.cloud/platform/access-and-identity/service-accounts/how-tos/manage-service-account-keys/)
for current key-management controls.
Do not treat deletion of a local JSON file or a GitHub secret as provider-side revocation.

When CI support is added, replace this status document with the actual setting names, verification
selector, credential renewal procedure, and cleanup coverage.
