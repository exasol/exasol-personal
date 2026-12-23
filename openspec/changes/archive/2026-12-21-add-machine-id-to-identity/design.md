## Context

`exasol init` builds `identity` as `exasol-personal;<deploymentId>;<infra>;<install>` and saves it
in the deployment state. Launcher pings read it from the state, and cloud VMs receive it through
the installation variables and the tofu variables, which only `exasol init` and `exasol config set`
write. The automatic version check runs under the deployment's exclusive lock and saves the state.

## Decisions

**One file in the launcher's directory.** The machine ID lives in `machine-id` next to the
launcher's deployments and history (`~/.exasol/launcher` on Linux and macOS,
`%LOCALAPPDATA%\exasol\launcher` on Windows). A launcher that finds no file takes the exclusive
lock on the launcher's directory, reads the file again, and only then writes it with mode 0600
through the existing atomic write, so concurrent launchers share one ID and a partly written file
never appears. This lock is the one the startup migration holds while it moves launcher files, so
creating the ID can wait behind a running migration; a launcher that cannot get the lock reads the
file once more and otherwise continues without the ID. A file that cannot be read or does not hold
32 lowercase hex characters is not overwritten; `identity` is then sent without the machine ID.

**A hash, stored as sent.** The value is the first 32 hex characters of the SHA-256 hash of a random
UUID, so a later best-effort source, such as the machine's own ID, can replace the UUID without
changing the format. The file holds exactly the value that is sent.

**Created only with the version check enabled.** The ID is read or created at `exasol init` with
the launcher version check enabled and at the automatic version check, which only runs when it is
enabled. `--no-db-version-check` has no effect on it, because it never reaches the launcher's state.
`exasol version --latest` sends the saved `identity` as it is.

**Key=value `identity`.** All parts become `key=value` pairs in a fixed order with `machineId`
first; the pair is left out when no machine ID is available. Values replace `;`, `=` and spaces with
`_`, extending the existing preset-name sanitising.

**Rewrite existing deployments at the automatic version check.** Before the ping, the check
converts an old positional `identity` to the new format, or adds the machine ID first to a
`key=value` `identity` saved without one because the ID was unavailable at that time, and saves the
state, so that ping already carries the new `identity`. Any other value is kept. Installation and
tofu variables are not rewritten, so deployed cloud deployments see no infrastructure change.

## Risks / Trade-offs

- Existing cloud deployments keep the old `identity` in DB pings, also after destroy and deploy,
  while their launcher pings carry the new one; both formats contain the deployment ID for joining.
- Several OS users, or Windows and WSL on one machine, report separate machine IDs until the
  machine-derived source exists.
- Deleting the launcher directory creates a new machine ID on the next check.
