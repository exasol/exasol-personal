# Azure deployment-test integration

Use this guide with the [shared GitHub setup and maintenance tasks](../ci.md#cloud-deployment-test-environments).
The deployment and cleanup workflows authenticate through GitHub OIDC to a Microsoft Entra
application. Your interactive Azure login is used to configure that identity, not to authenticate CI.

## Set up Azure

1. Select the intended subscription in the Azure portal and record its **Subscription ID** from
   **Subscriptions → your subscription → Overview**. Ensure it has billing and regional compute,
   disk, public IP, networking, storage, and Key Vault capacity for concurrent tests.
2. In the subscription's tenant, open **Microsoft Entra ID → App registrations → All applications**.
   The existing application is named `SaaS-Team-exasol-personal-ci`; confirm its tenant and access
   before reusing it. If replacing it, choose **New registration**, use a descriptive CI name,
   select accounts in this organizational directory only, and leave the redirect URI empty.
   Record **Application (client) ID** and **Directory (tenant) ID** from its Overview page.
3. Open **Certificates & secrets → Federated credentials → Add credential**, selecting
   **GitHub Actions deploying Azure resources**. Enter organization `exasol`, repository
   `exasol-personal`, entity type **Environment**, and environment `deployment-tests`.
   Give the credential a descriptive name. Verify the generated values below before saving.
4. Open **Subscriptions → your subscription → Access control (IAM) → Add role assignment**.
   Assign **Contributor** to the application's service principal using **User, group, or service
   principal**. Subscription scope accommodates the resource groups created by each test;
   Contributor grants broad management access within that subscription. A custom role based on
   the [preset's RBAC examples](../../assets/infrastructure/azure/README.md#permissions) can narrow
   operations, but must support both provisioning and cleanup. The administrator making the
   assignment needs role-assignment permission, such as Owner or Role Based Access Control Administrator.
5. For a new subscription, check **Resource providers** and register `Microsoft.Compute`,
   `Microsoft.Network`, `Microsoft.Storage`, and `Microsoft.KeyVault` if needed. Confirm that
   subscription policies permit the preset's Key Vault access policies and storage shared-key access.

| Federation field | Value for this repository |
| --- | --- |
| Issuer | `https://token.actions.githubusercontent.com` |
| Subject | `repo:exasol/exasol-personal:environment:deployment-tests` |
| Audience | `api://AzureADTokenExchange` |

Use the environment subject even when running from `main`; the job declares `deployment-tests`.
For another repository or a renamed environment, substitute its exact names. See Microsoft's
[OIDC setup](https://learn.microsoft.com/en-us/azure/developer/github/connect-from-azure-openid-connect),
[federated credential instructions](https://learn.microsoft.com/en-us/entra/workload-id/workload-identity-federation-create-trust),
and [role assignment instructions](https://learn.microsoft.com/en-us/azure/role-based-access-control/role-assignments-portal).

## Configure GitHub

Create the secrets under **Settings → Environments → deployment-tests → Environment secrets**.
Keep `AZURE_LOCATION` as an Actions variable; it is configuration, not a credential.

| Setting | Type | Value |
| --- | --- | --- |
| `AZURE_CLIENT_ID` | Environment secret | Application (client) ID, not an Object ID |
| `AZURE_TENANT_ID` | Environment secret | Directory (tenant) ID |
| `AZURE_SUBSCRIPTION_ID` | Environment secret | Target subscription ID |
| `AZURE_LOCATION` | Actions variable | Azure region name, for example `westeurope` |

The IDs are identifiers stored as secrets because that is how the workflows consume them.
No client secret, certificate, or `AZURE_CREDENTIALS` JSON is required. The location check also
accepts a legacy `AZURE_LOCATION` secret, with the variable taking precedence.

## Verify and troubleshoot

Follow [verification](../ci.md#verification-and-maintenance) with `suite=smoke` and
`os=windows-latest`, which currently selects only Azure. Check **Setup Azure credentials**,
then the test result and resource-group deletion. Verify the Azure part of nightly cleanup too;
it searches the configured subscription across regions.

A federation error usually requires checking the exact tenant, client ID, issuer, audience, and
environment subject. An authorization error after login requires checking the service principal's
role assignments and subscription policies. Quota or SKU errors require checking availability and
quota in `AZURE_LOCATION`. For a Graph lookup failure, inspect access to the CI principal's own
directory object; the preset reads that identity to tag deployments.

## Azure maintenance

OIDC requires no periodic client-secret rotation. Follow the [shared schedule](../ci.md#verification-and-maintenance)
to review application owners, federation, role assignments, regional quotas, and cleanup. If the
application survives removal of GitHub secrets, restore its existing IDs after checking its access.
When replacing the application, configure and verify the replacement before removing the old
federation and role assignments. Check the previous subscription for leftovers when moving CI.
