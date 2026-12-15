# CI/CD

The project uses GitHub Actions for continuous integration and delivery. Workflow definitions are in `.github/workflows/`.

Security policy for public-repo CI is defined in [Repository Security and Automation Governance](repository_security_spec.md) and [CI Security Best Practices](ci_security_best_practices.md).

## Automated Workflows

### CI Pipeline (`ci.yml`)

Runs automatically on every push to `main` and on pull requests targeting `main` or a release
line under `release/`:

- **Go Linting** - Runs `golangci-lint` and `tflint`
- **Python Linting** - Runs `ruff` and `mypy` on integration tests and documentation tooling
- **Unit Tests** - Runs Go unit tests with coverage
- **Launcher Tests** - Runs cloud-free Python launcher tests on Linux and Windows

A new push to a pull request or to `main` cancels that pull request's or branch's previous run, so only the latest commit is fully tested.

Build and launcher tests run on both `ubuntu-latest` and `windows-latest`, so Windows-only behavior — including Windows local deployments — is covered on every pull request. Unit tests and linting run on Linux only.

This is the only workflow that runs contributor code in pull request context. It is intentionally non-privileged and does not use deployment/release credentials.
All CI jobs declare explicit minimal permissions.

### Dependabot Auto-Merge (`dependabot-auto-merge.yml`)

Runs for Dependabot pull requests and enables auto-merge for Go and Python patch and minor version updates after required branch protection checks pass.
Eligibility is derived from the pull request's branch name: Go and Python updates that land on their ecosystem's grouped update branch (see `groups` in [`dependabot.yml`](../.github/dependabot.yml)) are routine and are approved immediately, since Dependabot cooldown already delayed their creation.
Any Go or Python Dependabot branch that falls outside its group is treated as a security update — Dependabot never assigns security updates to a group — and waits 7 days after PR creation before the workflow approves it and enables auto-merge, since Dependabot cooldown does not delay security updates.
GitHub Actions updates remain manual review items regardless of grouping.
Repository auto-merge must be enabled for this workflow to queue eligible pull requests.
The workflow uses `pull_request_target` only for pull request metadata (branch name, creation time, review status) and GitHub pull request operations; it does not check out or execute pull request code, and does not depend on Dependabot's commit-message metadata.
Scheduled rechecks run every 6 hours to pick up eligible open Dependabot PRs after the merge delay has elapsed.

Dependabot version updates use built-in cooldown periods before PR creation:

- GitHub Actions updates wait 7 days and remain manual.
- Go and Python patch updates wait 2 days.
- Go and Python minor updates wait 7 days.

The merge delay is separate from Dependabot cooldown: cooldown delays routine PR creation, while the workflow delay defers approval and auto-merge for ungrouped (security) PRs after they exist.
Auto-merge does not itself rebase Dependabot PRs; branch protection and Dependabot's own update behavior determine whether stale branches are refreshed before merging.

### Merge Workflow (`merge.yml`)

Runs automatically on every push to `main`:

- Builds binaries for Windows and macOS platforms
- Uploads build artifacts for verification

This ensures multi-platform compatibility is validated on the main branch.

### Orphaned Deployment Cleanup (`cleanup-orphaned-deployments.yml`)

Runs nightly (and on manual dispatch) to delete cloud resources left behind by failed or interrupted deployment tests, using the [cleanup tool](../tools/cleanup/README.md).
Deployments older than the configured age threshold are removed across AWS, Azure, Exoscale, and IONOS Cloud.

Deployments in the region CI currently deploys to (`AWS_REGION`) are removed once they are a day old, as are Azure, Exoscale, and IONOS deployments.
IONOS is searched across every location of the contract that the `IONOS_TOKEN` secret belongs to.
AWS resources outlive a change of deployment region, so the regions CI deployed to previously are swept as well, but on a longer grace period of three days, since nothing left there belongs to a recent test run.
Each AWS region and each other provider runs as its own job with its own threshold and credentials, so a failure in one does not stop the others. Add the outgoing region as a row whenever `AWS_REGION` changes, and drop a row once its region is known to be empty.
`AWS_REGION` must be a repository variable rather than a `deployment-tests` environment variable, because the job matrix is evaluated before the environment is attached.
Splitting by region also keeps a deployment from matching two search targets at once, which the cleanup tool rejects: AWS reports global resources such as IAM roles in `us-east-1` regardless of which region holds the deployment's instances.

## Manual Workflows

### Release Pipeline (`release.yml`)

Maintainers dispatch this workflow with an existing version tag; pushing a tag does not trigger it.
It checks out the tag it is given and never inspects branches, so releasing from the default branch
and releasing a patch from a release line work the same way. Dispatch it with the default branch
selected, so that documentation publication is accepted by the `github-pages` environment.

Three jobs run in order:

- `validate-docs` builds the tag's user documentation with a strict MkDocs build and rejects a tag
  whose documentation version cannot be derived. Invalid documentation therefore fails the release
  before anything is published.
- `goreleaser` builds and signs binaries for Linux, macOS, and Windows and creates the GitHub
  release with its artifacts. It runs in the protected `release` environment, which gates
  publishing and signing behind approval.
- `publish-docs` calls the documentation workflow for the release tag. It runs only for a stable
  tag, so a pre-release publishes no documentation version. A failure here leaves the release
  published, and dispatching the documentation workflow for the same tag republishes the same
  documentation version.

Tests are not part of this workflow; they run in CI before the commit is tagged. See
[Release Process](release.md) for the maintainer steps.

### Documentation Publication (`docs.yml`)

Versioned user documentation is published by this workflow, either by the
[release pipeline](#release-pipeline-releaseyml) for a stable release or by a manual dispatch.
GitHub Pages must be enabled with **GitHub Actions** as its source, and the existing
`github-pages` environment must allow deployments only from `main`.

The workflow accepts four inputs:

- `operation`: `publish` or `delete`.
- `source_ref`: an existing Git tag, a branch under `release/`, or a full 40-character commit SHA,
  required for publication.
- `version`: the published documentation version, either a release line such as `2.2` or a full
  version such as `2.2.0-rc1`. It is required for deletion and optional for publication when
  `source_ref` is named `v<version>` or ends in `/v<version>`. A stable source version derives its
  release line, so `v2.2.1` publishes `2.2`, and a pre-release derives its full version.
- `make_latest`: whether the published version takes the `latest` alias and the site root.
  `auto` grants it when no higher stable version is published, `yes` and `no` decide explicitly.

An explicit version can map historical documentation content to an older release line without
changing an existing release tag. For example, publish a reviewed snapshot based on a current commit
as `2.1`, or map its full commit SHA by supplying `2.1` explicitly. It is also the way to publish a
full stable version such as `2.2.0`.

Documentation is published per release line. Releasing publishes the line from its release tag, and
a later correction is published from that line's release branch, such as `release/v2.2` published
as version `2.2`. Publishing the branch replaces the line from its current tip, so content and
styling can change after a release without moving any release tag, and a patch can be reviewed
together with the documentation it changes. Branches outside `release/` are rejected, which
keeps publication from being requested against development work. A name that exists as both a branch
and a tag is rejected until `source_ref` is qualified with `refs/heads/` or `refs/tags/`. Protect the
`release/*` branches with a ruleset, as described in
[CI security best practices](ci_security_best_practices.md).

Documentation for a line that is not released yet is published with `make_latest` set to `no`, and
takes the alias on a later publication once the release is out.

Publication shallow-checks out the source once and builds its self-contained `user-docs/` directory,
including its content, configuration, scripts, and locked uv environment, before updating the
version catalog. Because the snapshot supplies the publishing script, a source revision predating a
workflow input rejects the publication request before any published version changes.

The highest published stable version carries `latest` and the site root, so publishing
documentation for an older release leaves both untouched. Release candidates never take the alias
and remain independently selectable. Set `make_latest` to `yes` to move the alias onto an older
version, for example after withdrawing a release, or to `no` to publish a new stable version
without fronting it yet. Deletion preserves all other versions and rejects removal of the version
referenced by `latest` until a newer stable version is published.

The version selector marks the version carrying `latest`. It reads the configuration built into
each published version, so a version published before that configuration existed shows the marker
only after it is republished. Readers may see a stale selector for up to ten minutes after a
publication, because GitHub Pages caches the version catalog it fetches.

All operations are serialized in request order, including a publication requested by a release. If
Pages deployment fails after the version catalog is updated, rerun the same operation to deploy the
complete stored catalog. A repeated deletion succeeds when the selected version is already absent
and redeploys that catalog.

### Deployment Tests (`tests-deployment.yml`)

Full end-to-end tests that create real cloud or local deployments. These are expensive and slow, so they run only when needed:

**Trigger manually via:**
- GitHub Actions UI: [tests-deployment.yml](https://github.com/exasol/exasol-personal/actions/workflows/tests-deployment.yml) → "Run workflow"

Security guards:
- Runs only by manual trigger (`workflow_dispatch`)
- Uses OIDC and short-lived AWS credentials
- Should be protected by an environment approval gate and ref restrictions in repository settings

Workflow input:
- `suite`: evidence selector (`all`, `cloud`, `smoke`, `chaos`, `local`; default `all`)
- `os`: OS selector for both cloud and local matrices (`all`, `ubuntu-latest`, `windows-latest`, `macos-latest`; default `all`)
- The workflow filters declarative cloud and local test plans before matrix expansion, so non-selected jobs are not created.
- Current enabled cloud rows:
  - AWS runs broad live evidence
  - Azure runs the smoke path
  - Exoscale runs the smoke path
  - IONOS runs the smoke path
- Current enabled local rows:
  - Linux AMD64 runs `tests-deployment-local` on `ubuntu-latest` twice, once on Podman and once on Docker, each with its own status. The Docker row first upgrades a runner whose Docker Engine is older than 29, the minimum local deployments accept
  - Windows AMD64 runs `tests-deployment-local` on `windows-latest` on Podman, because the hosted runner's Docker runs only Windows containers
  - macOS ARM64 runs `tests-deployment-local` on the self-hosted virtualization runner
  - Linux ARM64 coverage is deferred.
  - The Windows row runs most of the local suite. Two pseudo-terminal cases remain POSIX-only, and the VM sizing cases remain macOS-only, so Windows covers 22 of the 27 selected tests.
- After pushing a branch, dispatch local rows with `task github:trigger-deployment-tests SUITE=local OS=ubuntu-latest`, which runs both Linux engines (or `OS=windows-latest`, `OS=macos-latest`), then verify deployment, tests, cleanup, and the final commit status.
- The plan and pytest job summaries identify selected and omitted boundaries, providers, platforms, and specialized suites. STACKIT is reported as omitted until its deployment path works correctly.
- For credentials, cloud account setup, and upkeep, see [Cloud deployment-test environments](#cloud-deployment-test-environments).

**Warning:** Cloud rows create real infrastructure and incur costs; local rows create a real database deployment on the selected runner.

### Launcher Tests (`tests-launcher.yml`)

The same launcher suite the CI pipeline runs, dispatchable on its own when a targeted run is wanted without pushing a new commit or opening a pull request.

**Trigger manually via:**
- GitHub Actions UI: [tests-launcher.yml](https://github.com/exasol/exasol-personal/actions/workflows/tests-launcher.yml) → "Run workflow"
- After pushing a branch: `task github:trigger-launcher-tests OS=windows-latest`

Workflow input:
- `os`: OS selector (`all`, `ubuntu-latest`, `windows-latest`; default `all`)

On Windows, a failing run also uploads Podman machine state, container inspection and logs, listening ports, and the test deployment directory as a diagnostics artifact.

## Cloud deployment-test environments

Repository owners set up each cloud integration using its guide:

| Provider | Setup and maintenance | CI authentication |
| --- | --- | --- |
| AWS | [AWS guide](ci-clouds/aws.md) | GitHub OIDC and an IAM role |
| Azure | [Azure guide](ci-clouds/azure.md) | GitHub OIDC and a Microsoft Entra application |
| Exoscale | [Exoscale guide](ci-clouds/exoscale.md) | API key and secret |
| IONOS Cloud | [IONOS guide](ci-clouds/ionos.md) | User API token |
| STACKIT | [STACKIT guide](ci-clouds/stackit.md) | Service account key; CI integration pending |

### Shared GitHub setup

1. Choose a cloud account, subscription, contract, or project intended for disposable tests,
   with billing and sufficient quotas. Record its identifier, the CI identity, an accountable
   team, and a backup administrator in the team's access inventory; keep credential values out
   of repository documentation.
2. Configure the `deployment-tests` environment under repository **Settings → Environments**,
   including the reviewers and ref restrictions required by
   [repository security policy](repository_security_spec.md#3-protected-environments).
3. Keep cloud CI secrets only in the `deployment-tests` environment, where deployment tests and
   cleanup need them. Add each provider's secrets under **Settings → Environments → deployment-tests →
   Environment secrets**. Add variables
   under **Settings → Secrets and variables → Actions → Variables**, unless an environment
   override is needed. The guides use the names consumed by the existing workflows.
   Avoid duplicating these secrets at repository or organization scope. When diagnosing an old
   integration, check all three scopes: GitHub can also resolve repository and accessible
   organization secrets, but an environment secret with the same name takes precedence.
4. Verify the setup using the provider guide. A successful cloud login is only the first check:
   provisioning, database smoke tests, and resource deletion must also succeed.

The workflows supply `GITHUB_TOKEN` automatically. AWS and Azure use short-lived OIDC tokens;
recreating their GitHub settings does not require issuing static cloud access keys or passwords.
See [GitHub's environment-secret documentation](https://docs.github.com/en/actions/security-for-github-actions/security-guides/using-secrets-in-github-actions).

A job must declare `environment: deployment-tests` to receive these environment secrets and its
protection rules. Both cloud deployment tests and orphan cleanup already declare it. Other
workflows do not gain access merely by referring to the same secret name; preserve this boundary
when adding jobs or moving steps.

### Verification and maintenance

Dispatch [Deployment Tests](../.github/workflows/tests-deployment.yml) from `main`, choose `suite=smoke`,
and select an OS containing the intended provider in the cloud plan. The OS selector is not a
provider selector: inspect the plan summary for other cloud rows before approving a run.
Confirm the selected provider's job passes authentication, provisioning, tests, and teardown;
inspect the cloud console for leftovers after a failed or cancelled run.

The [nightly cleanup workflow](../.github/workflows/cleanup-orphaned-deployments.yml) shares these
credentials and environment protections.
Required environment reviews also apply to scheduled cleanup: check for waiting jobs, not just
failed jobs. Follow the [cleanup tool guide](../tools/cleanup/README.md) to discover and preview
resources before manual deletion. Cleanup uses `--owner=*` and can remove matching older developer
deployments in the same cloud scope; it is not restricted to resources created by GitHub runs.
Its provider coverage and retention are described under
[Orphaned Deployment Cleanup](#orphaned-deployment-cleanup-cleanup-orphaned-deploymentsyml).

Use this baseline maintenance schedule, with an owner assigned in the access inventory:

| When | Repository owner task |
| --- | --- |
| Weekly, and after failed or cancelled tests | Check recent cleanup results, waiting approvals, orphaned resources, costs, and remaining quotas. |
| Monthly | Review credential expiry dates, cloud permissions and trust, GitHub secret scopes, environment reviewers, and backup administrator access. |
| Before a credential expires or when policy requires rotation | Follow the provider's rotation procedure and verify deployment and cleanup with the replacement. |
| After identity, account, repository, environment, or region changes | Update the affected GitHub settings and cloud trust, verify the integration, and check the previous cloud scope for leftovers. |
| After suspected credential exposure | Revoke the credential at the cloud provider and replace it; deleting a GitHub secret alone does not revoke cloud access. |

Provider guides cover additional upkeep. These are contributor operations; interactive launcher
setup remains in the [user cloud documentation](../user-docs/content/cloud-deployment.md).

## Governance Controls

Changes to workflow definitions, shared GitHub Actions, and CI security documents are protected by [CODEOWNERS](../.github/CODEOWNERS).
GitHub Actions dependencies are updated automatically via [Dependabot](../.github/dependabot.yml).
