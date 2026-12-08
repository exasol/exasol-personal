# Deployment state & locking

Exasol deployments have a lifecycle that begins with `init` (or `install`), continues with `deploy`, and ends with `destroy`.

The launcher keeps this lifecycle consistent across command invocations with a **persistent state file** (`.exasolLauncherState.json`) in the deployment directory, which records the deployment's current workflow state and additional launcher metadata, and with a **deployment lock** that keeps concurrent launcher commands from conflicting.

Deployment compatibility also relies on a stable, plain-text deployment-version marker file (`.exasolLauncher.version`).

This document is an architecture guide for developers. It describes what is stored in these files, how commands lock a deployment, the invariants they must uphold, and the intended usage patterns.

## Persistent state: `.exasolLauncherState.json`

The persistent state file is the source of truth for the deployment's lifecycle.

It has two responsibilities:

- **Workflow coordination:** record the current workflow state so commands can enforce a consistent lifecycle across process invocations.
- **Launcher metadata:** persist additional launcher-level information that must survive restarts (for example, version-check bookkeeping and deployment compatibility metadata).

The version-checking feature stores its bookkeeping in this file; for details, see `doc/version_checking.md`.

The deployment compatibility mechanism reads the deployment version from the marker file (`.exasolLauncher.version`); for details, see [Deployment directory compatibility](deployment_compatibility.md).

### Key invariants

These are the invariants the code must preserve (independent of implementation details):

- The file must remain readable/writable by the launcher throughout the workflow.
- The workflow state is a **single, unambiguous value** at any point in time.
- Commands must treat the persistent state as the contract for what operations are safe/allowed next.
- The deployment version (used for compatibility checks) is written when the deployment directory is created and remains immutable for the lifetime of the deployment directory.
- The deployment-version marker is a long-term contract: its presence, identity, and location must remain stable over time so that future launchers can always perform compatibility checks before doing any work.
- Developers should avoid editing this file by hand; it is meant to be machine-managed.

## Workflow states (intended meaning)

The workflow states are the contract between commands (and across process restarts). They are also what `status` reports.

- `initialized`
    - The deployment directory is ready for `deploy`.
    - Written at the end of `init`, and after a successful `destroy`.

- `operationInProgress` (records which operation is in progress: `deploy`, `start`, `stop`, `destroy`)
    - Set at the start of long-running operations.
    - Helps `status` explain what is happening and helps the launcher distinguish “retry the same operation” from “conflicting operation”.

- `interrupted` (records which operation was interrupted and why)
    - Set when a command is interrupted (for example via Ctrl-C).
    - Used to decide what a user is allowed to retry.

- `deploymentFailed` (records a deploy failure)
    - Set when `deploy` fails in a non-interrupt way.
    - This state exists to prevent the launcher from silently continuing as if the deployment were healthy.

- `running`
    - Written after a successful `deploy` or `start`.

- `stopped`
    - Written after a successful `stop`.

## How commands should use state + lock together

Commands that mutate a deployment directory should follow a consistent, conservative pattern:

1. **Declare exclusive access** to the deployment (see [Deployment lock](#deployment-lock)).
    - This prevents concurrent launcher processes from modifying the same deployment directory at the same time.

2. **Read the persistent state** and **validate** that the requested operation is permitted.
    - The validation rules are the guard rails for safety and idempotency.

3. **Set `operationInProgress`** before starting any external/long-running work.
    - This makes the operation visible to `status` and to any later retry/recovery logic.

4. **Handle interrupts deliberately**.
    - If a command is interrupted, it should set `interrupted` with enough information to guide a safe retry.
    - When the operation succeeds, ensure any interrupt handling can no longer overwrite the final state.

5. **Commit a terminal state** on success.
    - `deploy`/`start` should end in `running`.
    - `stop` should end in `stopped`.
    - `destroy` should end in `initialized` so `deploy` can be run again.

6. **Commit a failure state** on failure (when appropriate).
    - `deploymentFailed` exists to make non-retryable `deploy` failures explicit.

Commands that only read state declare shared access, so they run alongside each other but not alongside a command that changes the deployment.

## Deployment lock

Every runnable command declares, as a command annotation, whether it reads the selected deployment (shared access), changes it (exclusive access), or takes no deployment lock; a unit test requires the declaration. The root pre-run takes the declared lock once, after deployment resolution and compatibility checks and before the deployment log session starts, and the launcher releases it when the command returns. `init` and `install` create the deployment directory before locking it, create it again if another command removes it while they wait for the lock, and remove what they created if the command fails while holding the lock and leaves it empty; the launcher's deployments root is never removed. `start` and `stop` also declare that a deployment in use skips them: they print the in-use error as a warning and exit successfully without running. Any other command whose deployment directory does not exist runs without the lock and reports the missing directory itself.

Deployment operations never lock: they assume that their caller holds the declared access, so an operation called from several commands, or from another operation, cannot lock the deployment twice. Code that is not one command on one deployment locks with a scoped helper: `exasol info`, `exasol status`, and the per-entry status in `exasol deployments list`, which report a deployment in use as `operation_in_progress` instead of failing, and the post-command version check, which updates version-check bookkeeping and skips the check while another command uses the deployment.

The lock is an operating system file lock that ends with the launcher process, so a crashed or killed launcher leaves no lock behind. The [locking package](../internal/locking/locking.md) owns lock files, holder records, and the errors that commands render: in use, with the holding commands; held by an older launcher version, with the unlock command; and no local folder with file lock support.

`exasol diag unlock` removes the locks that older launcher versions left in the deployment directory. It does **not** repair the workflow state, so use it only when no launcher of an older version is running for that deployment directory.

## Workflow diagram

The diagram below shows the conceptual state machine.

![Diagram](../images/state_machine.png)


