## Why

Version check pings only carry a per-deployment `identity`, so adoption can be counted in
instances but not in users, and users who create many deployments inflate the numbers
(SPOT-34560). A machine ID shared by all deployments of one launcher installation gives an
approximate user count without registration.

## What Changes

- The launcher stores a machine ID, the first 32 hex characters of the SHA-256 hash of a random
  UUID, in a `machine-id` file in its own directory when the version check is enabled, and reuses
  it for all deployments of the OS user.
- `identity` becomes key=value pairs with the machine ID first, for example
  `machineId=<hash>;product=exasol-personal;deploymentId=<id>;infra=<preset>;install=<preset>`.
- New deployments get the new `identity` at `exasol init`; existing deployments get it at the
  launcher's next automatic version check.
- If the machine ID cannot be read or created, `identity` is sent without it and no command fails.
- The privacy section of the user documentation and the changelog describe the machine ID.

## Capabilities

### Modified Capabilities

- `launcher-version-check`: version check pings carry a machine ID inside `identity`.

## Impact

- Launcher only; nano, C4, COS, the cloud installation scripts and the version check API pass
  `identity` through unchanged.
- Existing cloud deployments keep their old `identity` on the VM, also after destroy and deploy.
- The version check service and the DWH receive a new `identity` format next to the old one.
