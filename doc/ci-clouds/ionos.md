# IONOS Cloud deployment-test integration

Use this guide with the [shared GitHub setup and maintenance tasks](../ci.md#cloud-deployment-test-environments).
Deployment tests and nightly cleanup use a user API token for the selected IONOS Cloud contract.

## Set up IONOS Cloud

1. Select the intended contract in the Data Center Designer (DCD). Have a contract administrator
   provision a CI user and group using the
   [per-deployment data-center setup](../../user-docs/content/cloud/ionos.md#create-a-data-center-per-deployment).
   Enable **Create Data Center**, **Reserve IP**, and **Create Internet Access** for the group
   and add the CI user. The tests create their own data centers, so access only to an existing
   shared data center is insufficient.
2. Confirm that the user can discover and delete CI resources for cleanup. Review which other
   resources the user can access: cleanup searches all locations of the token's contract and
   IONOS resources do not carry an owner suitable for separating developers from CI.
3. Sign in as the CI user, open **Management → Token Manager**, generate an API token with an
   explicit validity period, and copy it immediately. Record its token ID and expiry in the
   team's access inventory for renewal/revocation. The token value is shown only once; if lost,
   generate a replacement. See [IONOS Token Manager](https://docs.ionos.com/cloud/set-up-ionos-cloud/management/identity-access-management/token-manager).
4. Check **Resource Overview** for total and per-server limits on cores, RAM, SSD storage, and
   reserved IPs. Plan capacity for concurrent CI and developer deployments; ask IONOS support
   to raise insufficient limits before enabling concurrent runs. For example, two CI deployments
   plus one developer deployment using the default single-node sizing need at least three
   reserved IPs and the combined compute/storage capacity. Actual needs depend on the selected
   tests, node count, and any larger instance types they exercise.

## Configure GitHub

Create the secret under **Settings → Environments → deployment-tests → Environment secrets**,
so only jobs using that environment can receive it.

| Setting | Type | Value |
| --- | --- | --- |
| `IONOS_TOKEN` | Environment secret | API token value from Token Manager |

The current workflows consume only `IONOS_TOKEN`; a token ID is useful for administration but is
not an authentication input. Do not add username/password secrets for this deployment path.
There is no IONOS location Actions variable consumed by the current workflow; see the
[user guide](../../user-docs/content/cloud/ionos.md#install) for deployment defaults.

## Verify and troubleshoot

Follow [verification](../ci.md#verification-and-maintenance) with `suite=smoke` and
`os=ubuntu-latest`; this currently also selects AWS. Verify creation and deletion of the data
center, server, volumes, and reserved IPs, then check the IONOS part of nightly cleanup.

For authentication failures, check token expiry and the effective GitHub secret. A
`CREATE_DATA_CENTER_PRIVILEGE` error requires checking the user's group privileges. Quota or
per-server-limit errors require reviewing the contract's Resource Overview, including resources
held by developers; replacing a token will not increase those limits.

## IONOS maintenance

Renew the token before its recorded expiry, allowing time for tests and subsequent cleanup to
finish. Create a replacement token, update `IONOS_TOKEN`, verify deployment and cleanup, and
revoke the old token in Token Manager. If a replacement uses another user, confirm it can still
clean up the previous user's deployments. Reassess access when the CI user's group or contract changes.

Follow the [shared schedule](../ci.md#verification-and-maintenance) to check quota headroom,
costs, and leftover reserved IPs and volumes, which remain billable when servers are stopped.
Keep access to the previous contract until its leftover deployments have been removed.
