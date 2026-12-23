# launcher-version-check Specification

## Purpose
Defines launcher update-check behavior, including semantic version ordering, prerelease handling, explicit version command output, and implicit update hint stream routing.
## Requirements
### Requirement: Automatic Launcher Update Hint Uses Semantic Ordering
The launcher SHALL show an automatic update hint only when the version-check service reports a launcher version with greater semantic version precedence than the current launcher version.

#### Scenario: Older official release is not an update for newer release candidate
- **WHEN** the current launcher version is `2.0.0-rc1`
- **AND** the version-check service reports `1.4.1`
- **THEN** the launcher does not show an automatic update hint

#### Scenario: Newer patch release is an update
- **WHEN** the current launcher version is `1.4.0`
- **AND** the version-check service reports `1.4.1`
- **THEN** the launcher shows an automatic update hint for `1.4.1`

#### Scenario: Equal versions are not an update
- **WHEN** the current launcher version is `1.4.1`
- **AND** the version-check service reports `1.4.1`
- **THEN** the launcher does not show an automatic update hint

### Requirement: Prerelease Versions Follow SemVer Precedence
The launcher SHALL compare prerelease versions according to semantic version precedence.

#### Scenario: Final release is newer than its release candidate
- **WHEN** the current launcher version is `2.0.0-rc1`
- **AND** the version-check service reports `2.0.0`
- **THEN** the launcher treats `2.0.0` as an available update

#### Scenario: Release candidate is newer than older final release
- **WHEN** the current launcher version is `1.4.1`
- **AND** the version-check service reports `2.0.0-rc1`
- **THEN** the launcher treats `2.0.0-rc1` as an available update

### Requirement: Explicit Latest Version Output Is Accurate
The `exasol version --latest` command SHALL distinguish newer, equal, and older reported versions in its user-facing text.

#### Scenario: Reported version is newer
- **WHEN** the current launcher version is `1.4.0`
- **AND** the version-check service reports `1.4.1`
- **THEN** the command says a newer version is available

#### Scenario: Reported version is equal
- **WHEN** the current launcher version is `1.4.1`
- **AND** the version-check service reports `1.4.1`
- **THEN** the command says the user is using the latest version

#### Scenario: Reported version is older
- **WHEN** the current launcher version is `2.0.0-rc1`
- **AND** the version-check service reports `1.4.1`
- **THEN** the command says the reported latest official version is not newer than the current launcher version

### Requirement: Invalid Version Data Does Not Produce Update Hints
The launcher SHALL NOT produce an automatic update hint when either the current launcher version or the reported latest version cannot be parsed as a semantic version.

#### Scenario: Reported version is invalid
- **WHEN** the version-check service reports an invalid version string
- **THEN** the launcher does not show an automatic update hint
- **AND** the check is handled as a best-effort failure

### Requirement: Version Check Output Streams Preserve Primary Command Output

The launcher SHALL write explicit version command output to stdout and implicit update metadata to stderr. The implicit update hint is call-to-action guidance written to stderr; the launcher SHALL suppress it only when the invoking command produces JSON output, and SHALL NOT gate it on an interactive terminal.

#### Scenario: Explicit current-version JSON report is primary output

- **WHEN** the user runs `exasol version --json`
- **THEN** the current launcher version is written as JSON to stdout
- **AND** the response is routed through the terminal output queue

#### Scenario: Explicit text latest-version report is primary output

- **WHEN** the user runs `exasol version --latest`
- **THEN** the human-readable latest-version report is written to stdout
- **AND** the report is routed through the terminal output queue

#### Scenario: Explicit JSON latest-version report is primary output

- **WHEN** the user runs `exasol version --latest --json`
- **THEN** the JSON latest-version response is written to stdout
- **AND** the response is routed through the terminal output queue
- **AND** the JSON response is not mixed with human-readable update text

#### Scenario: Implicit update hint is shown for text output

- **WHEN** a command other than `exasol version` discovers an available launcher update through the automatic update check
- **AND** the command is not producing JSON output
- **THEN** the update hint is written as a call to action on stderr, whether or not standard error is an interactive terminal
- **AND** the command's stdout remains reserved for primary command output

#### Scenario: Implicit update hint is suppressed under JSON

- **WHEN** a command other than `exasol version` discovers an available launcher update
- **AND** the command is producing JSON output
- **THEN** the launcher does not emit the update hint on any stream

### Requirement: Automatic launcher update checks SHALL follow successful commands
For eligible commands, the launcher SHALL perform the silent update check only after the command completes successfully. An available-update hint SHALL appear as final call-to-action guidance, subject to the existing JSON suppression rule.

#### Scenario: Successful command completes before update guidance
- **WHEN** an eligible command completes successfully and a newer launcher version is available
- **THEN** the automatic update check runs after the command has completed
- **AND** its update hint appears after the command's notices and primary result

#### Scenario: Interactive session receives update guidance on exit
- **WHEN** an interactive command starts a session and a newer launcher version is available
- **THEN** the automatic update check and any update hint occur after that session exits successfully

#### Scenario: Failed command does not check for updates
- **WHEN** an eligible command fails
- **THEN** the launcher does not perform the automatic update check for that invocation
- **AND** no automatic update hint is emitted

#### Scenario: Removed deployment state is skipped safely
- **WHEN** a successful `exasol remove` or `exasol destroy --remove` invocation removes the selected deployment directory
- **THEN** the launcher skips the automatic update check
- **AND** the removed directory is not recreated
- **AND** no automatic update hint is emitted

#### Scenario: Version command remains exempt
- **WHEN** a user runs `exasol version`
- **THEN** the launcher does not perform a separate automatic update check after the command

### Requirement: Version check identity carries a machine ID

The launcher SHALL store a machine ID of 32 lowercase hex characters, when the launcher version
check is enabled, in a `machine-id` file in the launcher's directory, and SHALL reuse it for all
deployments of the OS user. The `identity` sent with version checks for a deployment created by
`exasol init` SHALL consist of `key=value` pairs separated by `;`, with `machineId=<machine ID>`
first, followed by `product`, `deploymentId`, `infra` and `install`, and no value SHALL contain
`;` or `=`.

#### Scenario: Init creates the machine ID

- **WHEN** the user runs `exasol init` with the launcher version check enabled and no `machine-id` file exists
- **THEN** the launcher directory contains a `machine-id` file holding 32 lowercase hex characters
- **AND** the deployment's version check `identity` starts with `machineId=<that value>;`

#### Scenario: Deployments share the machine ID

- **WHEN** the user initializes two deployments with the launcher version check enabled
- **THEN** the `identity` of both deployments carries the same machine ID

#### Scenario: Init without version check creates no machine ID

- **WHEN** the user runs `exasol init` with `--no-launcher-version-check` and no `machine-id` file exists
- **THEN** the launcher directory contains no `machine-id` file

#### Scenario: Machine ID unavailable

- **WHEN** the `machine-id` file cannot be read or created
- **THEN** the command succeeds
- **AND** the version check `identity` has the `key=value` format without the `machineId` pair

### Requirement: Automatic version check upgrades existing identities

When the automatic version check runs and a machine ID is available, the launcher SHALL rewrite a
saved `identity` that is in the old positional format, or in the `key=value` format without a
machine ID, to the `key=value` format with the machine ID first, and SHALL send it with the same
check.

#### Scenario: Existing deployment gets the machine ID

- **WHEN** the automatic version check runs for a deployment whose saved `identity` is `exasol-personal;<deploymentId>;<infra>;<install>`
- **THEN** the version check request carries `machineId=<machine ID>;product=exasol-personal;deploymentId=<deploymentId>;infra=<infra>;install=<install>`
- **AND** later version checks of that deployment carry the same `identity`

#### Scenario: Deployment saved without the machine ID gets it later

- **WHEN** the automatic version check runs for a deployment whose saved `identity` is `product=exasol-personal;deploymentId=<deploymentId>;infra=<infra>;install=<install>` and a machine ID is available
- **THEN** the version check request carries `machineId=<machine ID>;product=exasol-personal;deploymentId=<deploymentId>;infra=<infra>;install=<install>`

