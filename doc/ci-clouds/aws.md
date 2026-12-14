# AWS deployment-test integration

Use this guide with the [shared GitHub setup and maintenance tasks](../ci.md#cloud-deployment-test-environments).
CI assumes an IAM role using GitHub OIDC; no IAM user access key is required.

## Set up AWS

1. Sign in to the intended test account with permission to manage IAM identity providers, roles,
   and policies. The existing integration uses the `exa-aws-dev-platform` account and role
   `PlatformGithubWorkflows`; confirm the account and role before reusing them.
2. In **IAM → Identity providers**, find or add an **OpenID Connect** provider with URL
   `https://token.actions.githubusercontent.com` and audience `sts.amazonaws.com`.
3. In **IAM → Roles**, find the existing role or create one for **Web identity** using that
   provider. Its trust relationship must allow `sts:AssumeRoleWithWebIdentity` for the provider,
   with the following conditions. Replace repository/environment names if setting up a fork.

   ```json
   {
     "StringEquals": {
       "token.actions.githubusercontent.com:aud": "sts.amazonaws.com",
       "token.actions.githubusercontent.com:sub": "repo:exasol/exasol-personal:environment:deployment-tests"
     }
   }
   ```

   These conditions belong inside the role's trust-policy statement, not its permissions policy.
   Preserve other approved consumers if the existing role is shared. See
   [AWS's OIDC role setup](https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles_create_for-idp_oidc.html).
4. Attach permissions for deployment and cleanup. Start by reviewing the checked-in
   [minimal policy](../../assets/infrastructure/aws/iam-policy.minimal.json) or
   [broad policy](../../assets/infrastructure/aws/iam-policy.broad.json), and scope access to the
   intended test account/resources. Tests manage EC2 networking, VMs, disks, S3, deployment IAM
   roles and instance profiles, and SSM parameters. Cleanup also needs discovery/list permissions
   for these resources; the preset policies are examples, not proof that cleanup has every permission.
   Verify both paths and resolve access-denied operations with the account administrator.
5. Confirm regional EC2 vCPU, public IP, and storage quotas support concurrent deployments and
   that organization policies permit the preset's resources.

## Configure GitHub

Set these Actions variables under **Settings → Secrets and variables → Actions → Variables**.
AWS needs no cloud credential secret in `deployment-tests`; its OIDC role trust is bound to that
environment, and its jobs use the environment's protection rules.

| Setting | Type | Value |
| --- | --- | --- |
| `AWS_CI_ROLE_PLATFORM` | Actions variable | Role ARN from the IAM role's Summary page |
| `AWS_REGION` | Actions variable | Target region, for example `eu-west-2` |

The [shared AWS action](../../.github/actions/setup-aws/action.yml) obtains short-lived credentials
for each job. Local CLI profiles and static AWS credential secrets are unnecessary for this path.

## Verify and troubleshoot

Follow [verification](../ci.md#verification-and-maintenance) with `suite=smoke` and
`os=ubuntu-latest`; this currently also selects IONOS. For broad AWS evidence, use `suite=cloud`
with the same OS. Inspect the plan before approval and confirm teardown as well as tests.

An assume-role error requires checking the role ARN, OIDC provider, audience, environment subject,
and job's `id-token: write` permission. Access-denied errors after login concern permissions,
permission boundaries, or organization policies. Verify cleanup's regional jobs, including global
IAM resources, rather than treating a passing deployment as sufficient evidence.

## AWS maintenance

OIDC requires no periodic access-key rotation. Follow the [shared schedule](../ci.md#verification-and-maintenance)
to review role trust, permissions, quotas, costs, and CloudTrail activity. Update
`AWS_CI_ROLE_PLATFORM` when replacing the role; retain access to clean up the old account.
When changing `AWS_REGION`, add the outgoing region to the cleanup workflow's historical-region
matrix and remove it only once empty. See [cleanup retention](../ci.md#orphaned-deployment-cleanup-cleanup-orphaned-deploymentsyml).
