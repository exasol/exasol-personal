## Context

See proposal.md for motivation.

Saved definitions live in one `sidecars.yaml` with a versioned `sidecars` map.
The config package reads and writes the whole document, and parsing fails on
the first invalid entry. Most sidecar operations hold the exclusive deployment
lock. `exasol sidecar list` and the MCP endpoint lookup hold the shared lock,
and `exasol info` and the MCP suggestion read without a lock. Reconciliation
removes every owned container that is not in the desired set.

Sidecars shipped in 2.4.0, so existing deployments hold a `sidecars.yaml` that
must keep working.

## Goals / Non-Goals

**Goals:**

- One file per sidecar, validated independently.
- Automatic, restartable migration from `sidecars.yaml`.

**Non-Goals:**

- New CLI commands for managing sidecar files. SPOT-34567 builds them on this
  format.
- Reading per-sidecar files with an older launcher.

## Decisions

**A saved file holds one definition with no wrapper.** Its top-level keys are
`enabled`, `container`, `endpoints`, and `volumes`, the same fields as one
entry of the former `sidecars` map. The file carries no `version` key. The
future `exasol sidecar add -f` reads the same shape. The file name names the
sidecar, so an absent `container.name` is filled from it and a different one
is invalid, as with an entry key before. The two scenarios on entry keys and
`container.name` are renamed for file names in the main spec directly, because
a delta matches the scenarios it keeps by name.

**Reading returns valid definitions and per-file errors.** The config package
returns a document of valid definitions plus a map from sidecar name to the
error of each invalid file. Each error is prefixed with the file's path
relative to the deployment directory, such as `sidecars/ingest.yaml:
container.restartPolicy: ...`. A file whose name is not a DNS label, or is
`database`, is keyed by its base name and carries a name error. Only files
ending in `.yaml` and not starting with `.` are read, so editor backups, lock
files, and other files are ignored.

**Callers decide what an invalid file means for them.**

- Operations on one named sidecar (enable, disable, status, config) return that
  sidecar's error. Removal deletes the file instead.
- Status without a name and `exasol info` add an entry carrying the error, and
  list adds the error to the catalog entry of that name.
- Reconciliation passes the invalid names to container removal and port
  publication as names to keep, so their containers and forwarded ports stay
  as they are, and records the error as that sidecar's failure.
- Host port selection and the MCP suggestion skip invalid files. The MCP
  lookup returns the error of an invalid `mcp.yaml`.

**Writes replace one file.** Saving a definition validates it and writes
`sidecars/<name>.yaml` atomically with mode 0600, creating the `sidecars`
directory with mode 0750. Removal deletes that one file. Writes still require
the exclusive deployment lock, as before.

**Migration runs inside the exclusive deployment lock.** A command migrates
right after it takes the exclusive lock, so the first command that changes the
deployment or reports status migrates it. The version check that follows most
commands takes the same lock and migrates too, so read-only commands see
migrated files from the next command on. Migration decodes `sidecars.yaml` as
a versioned map of raw YAML entries. It writes each entry as written to its own
file. It skips names that already have a file, and deletes `sidecars.yaml`
last. An invalid entry becomes an invalid file, which then affects only its own
sidecar. A `sidecars.yaml` whose top level cannot be decoded stays in place and
fails the commands that read saved definitions, so its sidecars are not removed
as absent.

## Risks / Trade-offs

[A user downgrades after migration] → The older launcher finds no
`sidecars.yaml` and reports no sidecars. Downgrades are outside the epic's
scope, and the files remain for a later upgrade.

[A read-only command runs first after an upgrade] → It holds no exclusive
lock, so it reports no sidecars. The version check after it migrates the
deployment.

[A migrated entry with a mismatched `container.name` becomes invalid] → Such an
entry already failed validation in `sidecars.yaml`, so no working sidecar
breaks. The error names the field in the new file.

[An invalid file's host ports are unknown] → Port selection cannot avoid them.
A collision surfaces as the existing host port conflict once the file is fixed,
with its recovery commands.
