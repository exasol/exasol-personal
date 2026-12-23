## ADDED Requirements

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
