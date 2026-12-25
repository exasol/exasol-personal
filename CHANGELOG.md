# Changelog

Notable user-facing changes to Exasol Personal are documented here.

## Unreleased

### Added

- Version checks carry a machine ID, a random hashed value that the launcher stores in a
  `machine-id` file in its directory and shares between all deployments of the OS user. The
  deployment identity sent with version checks consists of `key=value` pairs with the machine ID
  first. Existing deployments get it at the launcher's next automatic version check; the
  database of an existing cloud deployment keeps its previous identity. Deployments initialized with
  `--no-launcher-version-check` do not create or send it.
- Sidecar definitions in `sidecars.yaml` accept Kubernetes secret volumes. A `volumes` entry beside
  `container` with a `secret` from `exasol-database`, mounted read-only through `volumeMounts`,
  gives the application database connection values as files, which `podman inspect` and
  `docker inspect` do not show. Applications that can read the password from a file should receive
  it this way; passwords passed as environment variables remain visible to container inspection.
  A sidecar enabled from an earlier catalog template adopts a newer one after
  `exasol sidecar disable <name> --remove` and `exasol sidecar enable <name>`.
- Presets can include a `resources.yaml` file. Its resources override launcher
  resources with the same name, for every command on the deployment in the case
  of an infrastructure preset, and resolve relative local paths from the preset
  directory. A `resources.yaml` that is not valid, for example because it
  declares a `sha256` for a local resource or a field the launcher does not
  define, is ignored with a warning.
- `git+https://`, `git+http://`, `git+ssh://`, and `git+file://` locations are
  git repositories with or without a `.git` suffix.

- Added `exasol import`, which creates a table from a local Parquet file with columns taken from the
  file, without writing SQL. `--replace` replaces an existing table, `--append` adds the rows to an
  existing table with columns matched by position, `--upper-case-columns` names columns in upper
  case, double-quoted names in `--table` keep their case, and on Windows paths may use `\`
  separators.

  Example: `exasol import sales.parquet --table DEMO.SALES --append`

- The global option `--no-lock`, or the environment variable `EXASOL_LAUNCHER_NO_LOCK` set to `1`
  or `true`, runs a launcher command without waiting for or taking deployment, resource cache, or
  startup migration locks, and prints a warning on stderr. It is a workaround for machines where
  the launcher finds no local folder with file lock support, such as a container with the home
  directory on NFS, while no other launcher command uses the deployment. Launcher commands that run
  at the same time can then corrupt the deployment state.

  ```console
  $ exasol status --no-lock
  Warning: --no-lock is set, so this command runs without launcher locks. Launcher commands that run at the same time can corrupt the deployment state.
  ```

- On Linux and macOS, the environment variable `EXASOL_LAUNCHER_LOCKS_DIR` names an existing folder
  on a local disk in which launcher commands keep their locks, for machines where the launcher finds no local folder
  with file lock support, such as a container with the home directory on NFS. Commands log the
  folder, and fail with an error naming the variable if the folder does not exist, is writable by
  other users, or is not on a local filesystem.

  ```bash
  export EXASOL_LAUNCHER_LOCKS_DIR=/srv/exasol-locks
  ```

### Changed

- Local deployments now run Exasol Nano 2026.2.0-nano.9 (previously 2026.2.0-nano.8). This update
  adds direct export of tables and query results to Parquet files and fixes:
  - two vulnerabilities that let logged-in users access unauthorized data through SQL processing,
    and UDFs access shared memory owned by the database;
  - incorrect results for correlated subqueries, tuple `IN`/`NOT IN` predicates, analytic functions
    over windows with `NULL` values, and interval and decimal arithmetic;
  - query crashes and hangs, including a crash when recompressing `VARCHAR` columns on ARM64
    systems such as Apple Silicon Macs;
  - system timestamps that ignored the database time zone;
  - local CSV exports to `.zip` files.

  UDFs now consistently reject unsupported input column types, and some unsupported correlated
  `EXISTS` subqueries and `RATIO_TO_REPORT` window frames return an error instead of incorrect
  results.

- The resource cache of an earlier version is deleted at startup with a message, so its resources are downloaded again when next needed.
- A resource no longer needs a `sha256`. The build warns about each resource that is not pinned to fixed content, and a container image is pinned by the digest in its reference instead of a `sha256`.
- Preset arguments now match built-in preset names before locations. An unknown plain name lists the available presets; use a path-like argument or URI to resolve an external preset location.
- An `@` in a non-git preset URI is now part of the location instead of being rejected as a misplaced revision specifier, so a path or URL that genuinely contains one resolves. `exasol init https://example.com/preset.tar.gz@v1.0.0` now reports that it could not fetch that address rather than that `@ref` is only valid on git URLs.

- A launcher command that changes a deployment holds it for the whole command, and a command that
  cannot use a deployment because another launcher command uses it fails with an error that names
  that command, its process ID, and its start time. `exasol start` and `exasol stop` print this
  message as a warning and exit successfully without changing the deployment, and `exasol info`,
  `exasol status`, and `exasol deployments list` report such a deployment as
  `operation_in_progress`.

  Example output of `exasol deploy` while `exasol shell host` runs:

  ```text
  Error: /home/user/.exasol/launcher/deployments/default is in use by `exasol shell host` (process 4711, started 2026-12-08 09:15:02). Wait for it to finish or stop it, then try again.
  ```

- A launcher command that waits too long for the resource cache fails with an error that
  names each launcher command using the cache, with its process ID and start time, and
  `exasol diag cache` names them in its lock status.

- `exasol diag unlock` and `exasol cache unlock` remove only locks left by earlier launcher
  releases and report on stderr whether they removed one. They fail with an in-use error while a
  launcher command of this release uses the deployment or the cache, and they cannot detect
  whether a launcher of an earlier release still runs.

  ```console
  $ exasol diag unlock
  There was no deployment lock of an older launcher version to remove.
  ```

### Fixed

- A launcher command that crashed or was killed no longer leaves its deployment or the resource
  cache locked until `exasol diag unlock` or `exasol cache unlock` runs. A launcher's hold
  on a deployment or the cache ends with its process, and launcher commands no longer write lock
  files into deployment directories, the cache, or other directories selected with
  `--deployment-dir`.

- On macOS, a sidecar whose host port is already in use no longer leaves the other sidecars
  without host endpoints. Only that sidecar fails, with the port conflict and the
  `exasol sidecar config` commands that select another port.

- A sidecar's definition label, which container inspection shows, no longer contains a hash
  derived from the database password.

- Launcher commands started at the same time after an upgrade move deployments from their legacy
  location one after the other, and a command that waits for another command's move says so on
  stderr. They no longer leave a moved deployment locked or keep a deployment at its legacy
  location because the other command was moving it.

### Breaking Changes

- Launchers of this release and of earlier releases do not wait for each other, so do not run them
  at the same time. Commands of this release report a deployment or the resource cache
  that an earlier release locked as in use, naming the lock file and the unlock command that
  removes it, such as `exasol diag unlock -d dev` for a deployment selected with `-d dev`.

- Resources are now cached by content, so one copy serves every resource with the same location and content. `exasol cache list` and `exasol diag cache` therefore report the resources sharing an entry instead of a single resource and platform, and show each entry path relative to the cache root, which they print once as `Cache root:`. In `exasol cache list --json`, the `resourceId`, `platform`, `artifactPath`, and `resolvedPath` fields are replaced by `resourceIds`, `identity`, and `path`, and `sha256` is `null` for a resource declared without one.
- An earlier version cannot read the new resource cache. To go back to one, run `exasol cache clean --all` with that version first.
- Renamed `exasol cache clean --partial-downloads` to `exasol cache clean --incomplete`, and it now removes entries left behind by an interrupted operation. The previous flag targeted a location nothing wrote to, so it never reclaimed anything.

## 2.5.0 - 2026-11-18

### Added

- `exasol info` and `exasol info --json` list public database node endpoints with an `eligible`
  flag derived from saved installation policy and infrastructure endpoint outputs. Eligibility
  does not indicate current network availability.
  Existing single-host connection fields remain available, and connection instructions include a
  multi-host server list when the deployment supports it.

- Added IONOS Cloud as a cloud provider. `exasol install ionos` deploys Exasol Personal on dedicated
  core servers in your IONOS Cloud contract, authenticated with an API token from `IONOS_TOKEN`.
  Nodes are sized as `<cores>x<ram_gb>` with `--instance-type`, and `--datacenter-id` deploys into an
  existing data center instead of creating one. Without `--cpu-family`, the first CPU family that
  the data center offers is used.

  Example: `exasol install ionos --instance-type 4x16 --data-volume-size 200`

- Added sidecar host port selection. `exasol sidecar enable` saves a free host
  port for each named published port, starting at the catalog's `hostPort`,
  and automatic database ports skip host ports saved for sidecars.
  `--ports <port-name>:<host-port>` saves an exact host port.
  `exasol sidecar list` reports host ports by port name, and
  `exasol sidecar config get`, `set --ports`, and `reset` manage a saved
  sidecar's host ports and apply a change to a running sidecar immediately.
  Examples: `exasol sidecar enable mcp --ports mcp:14896` and
  `exasol sidecar config reset mcp ports`.

- On Windows without a container engine, `exasol install local` asks whether to install Podman or
  Docker Desktop through Windows Package Manager and keeps the choice as the deployment's
  `container_engine`. A deployment set to `docker` installs Docker Desktop when it is missing, and
  the launcher starts a Docker Desktop it installed and waits up to 10 minutes for it to run Linux
  containers. `--auto-approve` installs Podman.

  Example: `exasol install local --container-engine docker`

- When the container engine `auto` chose for a new local deployment is installed but cannot be
  used, `exasol install` and `exasol deploy` state why and offer the other engine in a terminal,
  including its installation on Windows, and keep the accepted engine as the deployment's
  `container_engine`. Explicitly selected engines, runs with `--auto-approve`, and runs without a
  terminal keep the engine and fail with directions to select the other one.

### Changed

- On Linux and Windows, `container_engine` `auto` uses an installed Docker before Podman. If Docker
  Desktop is set to Windows containers, `auto` uses Podman instead and says how to switch Docker
  Desktop to Linux containers. A Docker whose daemon is not running is still chosen, so start it or
  select Podman with `exasol config set --container-engine podman`.
  Without either engine, Linux still uses Podman, and `--auto-approve` on Windows still installs
  Podman. Deployments that already started keep their engine.

- New cloud and local deployments accept any number of database sessions, and `exasol connect`
  can use the public database endpoints exposed by the infrastructure preset with the shared
  certificate fingerprint. Deployments without recorded multi-node support keep using their primary
  host; deployments created by earlier launcher versions keep their session limit until you remove
  it as described in
  [Upgrade to 2.5](https://exasol.github.io/exasol-personal/latest/upgrade/#upgrade-to-25).

- The MCP sidecar is published on host port `4896` when it is free, and on
  the next free port otherwise.

- Cloud deployments now install Exasol 2026.1.2 by default (previously 2026.1.0). This update fixes
  Parquet imports that never finish, such as loading the sample data with `exasol connect -f
  sample.sql`. Existing deployments keep their version.

### Fixed

- On Windows, launcher commands that use the same deployment at the same time no longer fail or
  leave its lock behind when another process briefly holds one of its lock files open. The
  launcher retries the lock operation instead.

- A `docker` command that reaches a Podman daemon, such as one a Podman machine serves on Windows,
  is no longer reported as an outdated Docker Engine. With `container_engine` set to `auto`, the
  launcher uses Podman for it, and a `docker` deployment fails with a message that names Podman.

- `exasol destroy` in a terminal can destroy a local deployment whose container engine was
  uninstalled. After confirmation it deletes the deployment's data and files, and names the
  commands that remove the containers and network the engine may still hold. Runs with
  `--auto-approve` or without a terminal still fail.

- Local Podman deployments install and start again on WSL 2.6 and other kernels where Podman
  cannot set up the deployment network. The database starts without that network, and sidecars,
  which need it, report the failure with a call to action: on Windows and inside WSL, run
  `wsl --update`, as sidecars on Podman need WSL 2.7 or later.

  Example: `cannot enable sidecar "mcp": Podman could not set up the deployment network
  (nftables error)`.

- `exasol start` prints the connection instructions of a running database
  when only sidecars fail to start.

- On macOS, sidecar status reports no endpoint for a port whose forward is
  not open, instead of an address inside the local VM.

- `exasol connect` accepts quoted schema and table names when creating a table from a local
  Parquet file, keeping their case and spaces. Schema names with spaces are not supported yet.

  Example: `CREATE TABLE PQ."Sales Q" AS (IMPORT FROM LOCAL PARQUET FILE 'sales.parquet')`

- `exasol install exoscale` creates deployments again. Exoscale no longer allows new Private
  Networks, so every installation failed with `Operation 'create-private-network' not enabled`;
  new deployments connect their nodes through a VPC instead. Existing deployments keep their
  Private Network and can still be stopped, started, and destroyed.

### Breaking Changes

- The Exoscale API key needs access to the `networking` service to create the VPC of a new
  deployment. Keys of a restricted role fail with `Forbidden by role policy for networking` until
  the service is added to the role with the Exoscale CLI or API, as described in
  [Configure IAM access](https://exasol.github.io/exasol-personal/latest/cloud/exoscale/#configure-iam-access).

- Launcher-managed files move from `~/.exasol/personal` to platform-specific
  locations. Deployments and SQL history move to `~/.exasol/launcher` on Linux
  and macOS, and `%LOCALAPPDATA%\exasol\launcher` on Windows. The cache settings
  file becomes `resources.yaml` under `~/.exasol/launcher` on macOS and in the
  platform configuration directory on Linux and Windows. The runtime
  cache moves to `exasol/launcher/resources` in the platform cache directory.
  The first command after an upgrade moves existing files, reports each move,
  deletes the old runtime cache, and removes the old directories it leaves
  empty. A deployment that is in use, whose state cannot be checked, or whose
  name already exists at the new location stays at the old location. A daily
  call to action explains how to release a running or locked deployment, for
  example `exasol stop --deployment-dir ~/.exasol/personal/deployments/default`.
  Guidance appears once per local calendar day per deployment in text output;
  `--json` suppresses it without consuming the next text reminder. State-check
  failures, collisions and other migration failures remain visible diagnostics.
  Each later command retries the move, independently of reminder frequency.
  Cache settings and SQL history already at the new location take precedence
  over the old files.
  A `--deployment-dir` path to the old location of a moved deployment selects
  its new location. Named and implicit default selection use a deployment
  kept at the old location when no matching path exists at the new location,
  and `exasol deployments list` includes it. A matching new path takes
  precedence for selection and listing. Earlier launcher versions do not
  find migrated deployments.

## 2.4.0 - 2026-11-04

### Added

- New built-in cloud deployments store read and write credentials for the default BucketFS bucket
  in `secrets.json`, ready for HTTPS file uploads after installation.

- Local deployments on Linux and Windows can run on Docker. The new `container_engine` option
  accepts `auto` (the default), `docker`, or `podman`; `auto` uses Podman when it is installed,
  and otherwise an installed Docker that runs Linux containers. Docker deployments need Docker
  Engine 29 or later. The launcher never installs or starts Docker. A deployment keeps the engine it first started on, deployments created by earlier
  versions keep Podman, and `exasol diag local` reports the engine in use. Docker restarts a
  running deployment's database and sidecars when its daemon starts again, for example after a
  reboot, once the deployment has been stopped and started again after installation:

  ```bash
  exasol install local --container-engine docker
  ```

- `exasol connect` now creates a table from a local Parquet file, with columns taken from the file:

  ```bash
  exasol connect -c "CREATE TABLE DEMO.SALES AS (IMPORT FROM LOCAL PARQUET FILE '/data/sales.parquet')"
  ```

- Added `exasol sidecar list`, `enable <name>`, `status [name]`, and
  `disable <name>` with JSON output. The launcher keeps sidecar definitions in
  a deployment-owned `sidecars.yaml`, under a `sidecars` map keyed by sidecar
  name, accepts edits to them, and uses the saved values for later operations.
  Disable keeps the saved definition with `enabled: false`, so enabling it
  again restores edits such as a changed host port, and
  `exasol sidecar disable <name> --remove` deletes the definition so the next
  enable starts from the catalog template. Repeating either form reports that
  there is nothing to remove. Status without a name reports every saved
  sidecar. Enabled sidecars follow local
  deployment start, stop, and destroy, reporting runtime and reconciliation
  status. Status clears recorded failures when live inspection verifies the
  desired outcome. Start reconciles edited definitions and reports sidecar
  failures separately from database state. Sidecars restart after any exit
  unless their definition sets another `restartPolicy`. A sidecar that fails to
  start names the cause and points at `exasol sidecar status <name>` for the
  full diagnosis. Connection values reach containers through an owner-readable
  file the launcher removes once the container is created. macOS publishes a
  declared host port through the local runner's live forwarding. Cloud
  deployments report that sidecars are unsupported for their type. Status
  reports a complete URL for a published port that declares an application
  protocol. Containers accept a Kubernetes `readinessProbe` with an `exec`,
  `httpGet`, or `tcpSocket` handler; status reports `health` as `starting`,
  `serving`, or `failing` with the probe failure, and enable waits while a
  sidecar starts unless `--no-wait` is given. The catalog includes the official
  Exasol MCP server for local deployments with read-oriented query tools,
  restarted whenever its process exits, reported by status as
  `http://127.0.0.1:4896/mcp` and serving once its `/health` probe succeeds.
  Examples: `exasol sidecar enable <name>`, `exasol sidecar enable mcp`, and
  `exasol sidecar enable mcp --no-wait`.

- Added `exasol mcp` for local deployments. `exasol mcp enable`, `status`, and
  `disable` manage the MCP server sidecar like the matching `exasol sidecar`
  commands, and `exasol mcp instructions <client>` prints the command or
  configuration entry that registers its endpoint with Claude Code, Claude
  Desktop, Codex, Cursor, VS Code, Gemini CLI, OpenCode, or Continue.
  The connection instructions that `install` and `start` print gain an
  `=== MCP Server for AI Agents ===` section with the endpoint or how to enable
  it, and `exasol info` lists every saved sidecar with its endpoints, in text
  and as a `sidecars` array in JSON. The next steps of `exasol info` for a
  running deployment suggest enabling the MCP server or showing client setup
  instructions. A new "Connect an AI agent" documentation page covers the
  workflow.

  ```bash
  exasol mcp enable
  exasol mcp instructions claude-code
  ```

- Added a **CLI reference** page to the user documentation, listing every command and option of the
  launcher, including the preset-specific flags that `exasol install` and `exasol init` add for each
  preset.

- Added published guidance for scripting the launcher, cloud resource costs, release notes,
  product terminology, and troubleshooting. The glossary defines the terms used across the
  documentation, and abbreviations such as SLC and UDF show their meaning on hover. The
  troubleshooting page is organized by symptom and covers launcher `PATH`, local container-runtime,
  port-conflict, deployment-lock, and cloud authentication problems.

### Changed

- Commands run from inside a deployment directory without `--deployment-dir` or `-d` now report
  the deployment they act on, as they already do for the default and named deployments:

  ```text
  Using deployment in current directory: /home/me/.exasol/personal/deployments/dev
  ```

- New local deployments on Windows hosts that have Docker but not Podman run on Docker instead of
  asking to install Podman. Run `exasol install local --container-engine podman` to install and
  use Podman instead.

- `--tofu-update-lockfile` is now offered only by deployments whose infrastructure preset uses the OpenTofu backend. It stays available for OpenTofu-backed `exasol install` and `exasol deploy`, is no longer listed in the help of a local preset or deployment, and is rejected with an error naming the preset when passed to one.

  Example: `exasol install local --tofu-update-lockfile` reports `unsupported deployment option: infrastructure preset "local" does not support --tofu-update-lockfile`.

- Failed Podman and Docker commands now report the container engine's own error alongside the exit
  status, without `--verbose`, and a failed deployment records the engine's error output in
  `deployment.log`. Nested causes are retained, including network teardown failures. See the
  [troubleshooting guide](https://exasol.github.io/exasol-personal/latest/troubleshooting/#rootless-netns-kill-network-process-permission-denied-on-ubuntu)
  for the Ubuntu 26.04 AppArmor correction needed when Podman cannot stop its rootless network helper.

  Example: `failed to start Nano container exasol-db-<id>: exit status 126: Error: netavark:
  nftables error: "nft" did not return successfully while applying ruleset`.

- New local database containers use a deployment-specific bridge network with
  the `database` DNS alias. Existing containers adopt it on their next explicit
  `exasol stop` and `exasol start`. On older WSL kernels, including WSL 2.6,
  Podman cannot set up this network; update WSL or see Troubleshooting for a
  workaround.

- `exasol shell host -- <command>` now runs a command directly on the deployment host while the
  command without arguments continues to open an interactive shell.

- `exasol --help` now names the Exasol Launcher, rather than Exasol Personal, as what selects the
  default deployment directory. The documentation follows the same distinction: Exasol Launcher is
  the command-line tool, and Exasol Personal is the product and the license the database is
  provided under.

- Local deployments now run Exasol Nano 2026.2.0-nano.8 (previously 2026.2.0-nano.3). This update
  fixes:
  - a vulnerability that let malformed login packets crash the database's connection server;
  - incorrect query results for window functions on self-joined tables, `BETWEEN` and
    `TYPEOF`/`DUMP`/`IN`/`EXISTS` expressions over outer joins, joins over `UNION ALL`, `IN`
    subqueries involving `NULL`, and casts of negative `DOUBLE` values to `VARCHAR` and of
    single-digit strings to `DECIMAL`;
  - query compilation hangs and internal errors with complex subqueries, `NULLIF`/`CASE`
    expressions, and views projecting `NULL` joined with `USING`;
  - login hangs and wrong statement IDs when reconnecting sessions;
  - two vulnerabilities that let logged-in database users access unauthorized data;
  - incorrect results for correlated aggregate subqueries, tuple `IN`/`NOT IN` predicates,
    `GREATEST`/`LEAST`, and high-precision `MEDIAN` and percentile calculations;
  - query, connection, and Parquet reader crashes, connection and session-restore hangs, and
    temporary database RAM retained until transaction end;
  - failures importing invalid UTF-8 data with an error table and incorrect nullable metadata
    for virtual schema columns.

  Error messages for missing or misconfigured script language containers are also clearer.
  Nano also adds preview support for more expressions involving ARRAY and VECTOR values.

### Fixed

- On macOS, enabling a sidecar port on a VM started by an older local runner now explains
  how to recover: run `exasol stop` and `exasol start`, then retry the sidecar command.

- The connection instructions that `install` and `start` print and the next steps of
  `exasol info` now select the deployment in every command they show, for example
  `exasol connect -d dev` for a named deployment or `exasol stop --deployment-dir <path>` for
  one outside the launcher's deployments directory, so the commands work from any directory.

- Interrupting `exasol deploy` or `exasol destroy` with Ctrl+C, `kill`, or SIGTERM now stops
  OpenTofu gracefully and waits for it to save its state before the launcher exits and reports
  the deployment as interrupted. Previously the launcher exited at once, so resources being
  created could be missing from the state and survive a later `exasol destroy`, and OpenTofu
  kept running in the background when only the launcher received the signal.

- Terminal messages queued during startup now appear before command execution, so the selected
  default or named deployment directory is visible before an interactive `exasol connect` session
  opens. Remaining committed notices and results appear after completion, even on failure, with
  recovery guidance after the error. Automatic update guidance is checked only after success,
  and `install` displays the EULA only after deployment succeeds. Notices stay on stderr and JSON
  stdout remains machine-readable.

- Fixed STACKIT deployments failing during Object Storage setup and server creation. The
  provider now retries concurrent storage initialization, bootstrap bucket policies use supported
  conditions, and Ubuntu image selection matches x86_64 servers. Unchanged bootstrap files no
  longer cause server replacement during stop/start.

- `exasol init --help` and `exasol install --help` now list `--no-launcher-version-check`, the flag
  that disables the automatic check for new launcher releases. The flag was always accepted, but
  did not appear in the help output.
- Debug logging of database connections no longer includes the database password. Previously,
  `--log-level debug` and the deployment's `deployment.log` could contain the password in the
  logged connection string; connections are now logged by user, host, and port.

### Breaking Changes

- New local deployments initialize the `sys` database user with a unique generated password instead
  of `exasol`. The password is stored in the deployment's `secrets.json`, and `exasol connect` uses
  it without extra setup; scripts that connect with other clients should read it from that file.
  Existing local deployments keep their current credential.

## 2.3.0 - 2026-09-21

### Added

- Added an **Install with AI Agent** section to the README, showing the single `claude`/`codex` command that has an AI coding agent install the [Exasol agent skills](https://github.com/exasol-labs/exasol-agent-skills) and set up Exasol Personal.

- Enabled Virtual Schema support in local deployments when the required adapter runtime and dependencies are installed.

- Added `rust` as an alias of `exasol slc install` and `exasol slc update`, which installs the Rust script language container required by Rust UDFs. The launcher resolves the latest [language-container-rs](https://github.com/exasol-labs/language-container-rs) release, picks the asset matching this machine's CPU architecture, and installs it under the alias `RUST`. It behaves like every other `slc install <alias>` call, including the restart confirmation, `--auto-approve`, and `--no-restart`. `exasol slc update rust` re-resolves the latest release and does nothing when it has not moved, and `exasol slc remove rust` and `exasol slc list` work as they do for any other container.

  Example: `exasol slc install rust --auto-approve`

  Because "latest" cannot be pinned, this download is protected by TLS and by validating the container's shape — the same as `exasol slc custom install --source <https-url>` — and not by a checksum like the official catalog. To install a specific build instead, use `exasol slc custom install --alias RUST --language rust --source <path-or-url>`.

- Added `exasol slc custom install` and `exasol slc custom update` to manage user-supplied (custom) script language containers in local deployments, for languages the official catalog does not ship — for example a Python container with extra packages. Custom containers are removed with the existing `exasol slc remove <alias>`, which handles both official and custom containers.

  The container is given as `--source`, which takes either a local tarball or an `https` URL, together with the `--alias` used in `CREATE <alias> SCALAR SCRIPT` and the `--language` it provides.

  Example: `exasol slc custom install --source ./my-python.tar.gz --alias MYPY3 --language python --auto-approve`

  Like the official commands, a custom install or update restarts the database to mount the container, so it accepts `--auto-approve` to skip the confirmation and `--no-restart` to record the container and activate it on the next start instead. If the container cannot be made available, the database still starts and the command reports that the container is recorded but not active.

  `exasol slc list` now shows custom containers alongside official ones with a status column, and `--json` marks them with a `custom` type and an `available` field.

- Added support for "local" deployments on Linux. This requires `podman` to be available.

- External preset URIs now accept an optional `#<subpath>` fragment that selects a subdirectory within the resolved source. This lets a single git repository or archive host multiple presets and picks one via `repo.git@v1#infra/aws`. Supported on git URLs, archive URIs (`.tar.gz`/`.tgz`/`.zip`), and local directories, across `http`/`https`/`file` schemes.

- Added local Parquet support via `exasol connect`

- Added support for "local" deployments on Windows amd64. The database runs through host Podman inside Podman's default machine. If `podman` is missing, the launcher offers to install it with Windows Package Manager, refreshes `PATH`, and prepares the default machine; installing Podman may request administrator approval. Podman's default machine is shared host-wide, so the launcher never changes an existing machine's configuration and leaves it running when a deployment is stopped or destroyed. `exasol shell host` and `exasol shell container` are not supported on Windows, and Windows arm64 is not supported for local deployments.

  Example: `exasol install local --auto-approve`

- Added a global `--auto-approve` flag, accepted by every command like `--log-level`, which approves confirmation prompts without asking. It covers local runtime host preparation for `exasol deploy`, `exasol install`, and `exasol start`.

  Example: `exasol --auto-approve install local`

### Changed

- macOS local deployments now store Nano data in host-visible deployment
  storage, making persistent `/exa` files available to host tools.

- macOS local deployments now run the VM guest that belongs to the launcher's
  runner. A deployment created by an earlier launcher rebuilds its guest on the
  next `exasol start`, which takes longer than usual once and keeps its
  database contents.

- `exasol install <preset> --help` and `exasol init <preset> --help` now describe the selected preset instead of every built-in preset. The help shows the preset's description, the installation presets compatible with it, and usage and examples for that preset; selecting an installation preset as well describes both. Without a preset argument, `exasol install --help` and `exasol init --help` keep the full preset overview and compatibility matrix.

  Example: `exasol install local --help` reports "Infrastructure preset `local`" with `Compatible installation presets: local`, and suggests `exasol install local local`.

- Local deployments now select and persist a concrete database port during initialization, keep it stable across restarts, allow port changes while stopped, and provide actionable recovery commands when the configured port is unavailable.
- Documented named deployments, the `exasol slc` command group, and `exasol diag local` in the README, and made clear which features apply to local versus cloud deployments. Named deployments now have their own README section (they apply to both deployment types, not just cloud), a new section covers UDFs and script language containers, and the Limitations section no longer states that UDFs are unavailable on local deployments.
- macOS local deployments now run the same Podman installation used on Linux inside a managed VM. The VM launcher is responsible only for VM lifecycle, port forwarding, shared files, and command execution; deployment state no longer exposes its SSH transport.
- Cloud deployments now provision Ubuntu 24.04 LTS instances instead of Ubuntu 22.04 LTS on all supported cloud providers (AWS, Azure, Exoscale, STACKIT). Ubuntu 22.04 only offers a Podman version that predates the Quadlet systemd generator, which Data Lakehouse Turbo requires.

### Fixed

- `exasol status` now explains what to do when it reports `database_connection_failed`, which
  previously printed no message at all.

- `exasol slc install` and `exasol slc update` now accept the flavors shown by
  `exasol slc list`, in addition to aliases. The list displays aliases first and recommends them
  as the stable identifiers for commands.

- Fixed a failed local `start` or `stop` leaving the deployment in a state that rejected the
  commands needed to recover. `exasol status` reported `interrupted` and `exasol config set` was
  refused, so a deployment that failed to start could not be reconfigured and started again. Such
  a deployment now reports `stopped` on every supported platform, and the failure explains what to
  do next whether or not the launcher can identify the cause.

  Example: `exasol config set --ports auto` followed by `exasol start`

- `exasol destroy` and `exasol remove` no longer report success without doing anything when no terminal is attached. Such a run now proceeds as though `--auto-approve` had been passed. Detection of an attached terminal was also corrected, so a command redirected from the null device is treated as unattended rather than interactive.
- `exasol deployments list` now reports the same live status as `exasol status` instead of treating persisted workflow state as current state. Deployment checks run concurrently under one five-second bound.
- `exasol status` now stops waiting after five seconds by default instead of hanging indefinitely on an unresponsive deployment. Use `--timeout <seconds>` to select another positive limit, for example `exasol status --timeout 10`.
- Fixed `exasol connect` omitting its shell exit hint when standard input was piped and emitting it for interactive `--json` sessions. The hint now follows the CLI output contract: it is written to stderr for text shell sessions and suppressed under `--json`.
- Fixed Data Lakehouse Turbo activation failing on cloud deployments. Activating the feature in the AdminUI hung on a spinner and reported `Activation status for database Exasol could not be retrieved`. Podman is now installed during cloud-init on all supported cloud providers (AWS, Azure, Exoscale, STACKIT), and the provisioned hosts now ship a Podman release that includes the Quadlet systemd generator the feature depends on. Deployments created before this change must be recreated to pick it up.
- Cloud deployments now fail with a clear error when a node's SSH host key cannot be retrieved, instead of stalling the installation with no diagnostic.
- Cluster synchronization during cloud deployments now gives up with a clear error when a node cannot be reached, instead of retrying indefinitely.

### Breaking Changes

- Commands that ask for confirmation now proceed without asking when no terminal is attached, as though `--auto-approve` had been passed. This covers `exasol destroy`, `exasol remove`, and the database-restarting `exasol slc` operations, and it applies however standard input is redirected, so a piped answer no longer declines them. Local runtime host preparation is the exception and still requires an answer or `--auto-approve`. Scripts that relied on a redirected `exasol destroy` declining must stop invoking it.
- Local deployments now publish the database port on `127.0.0.1` instead of on all addresses, so it is no longer reachable from other hosts. The documented connection endpoint is unchanged; use a cloud deployment if the database must be reachable over the network.

## 2.2.0 - 2026-08-06

### Added

- Added named deployment selection with `--deployment` / `-d`, so users can manage multiple deployments under the default Exasol Personal deployment root without passing full directory paths.

  Example: `exasol status --deployment demo` targets the named `demo` deployment. `--deployment` and `--deployment-dir` cannot be used together.

- Added `exasol deployments list` to show default and named deployment directories and their deployment status (`not_initialized`, `initialized`, `operation_in_progress`, `interrupted`, `deployment_failed`, `stopped`, or `running`), the same status vocabulary as `exasol status`.

  The list helps users distinguish the default deployment from named deployments and see at a glance which ones are deployed and running.

- Added the `exasol slc` command group (`install`, `list`, `update`, `remove`) to manage official script language containers (SLCs) in local deployments. Local deployments ship without any SLC, so UDFs in a given language only run once its container is installed.

  Example: `exasol slc install python3` installs the official Python 3 SLC so `PYTHON3` UDFs work; `exasol slc list` shows what is installed.

- Added `exasol diag local` to report local deployment runtime and reachability state — VM status, guest IP, bound host ports, per-port reachability, database readiness, and platform support — as JSON. It is safe to run whether or not the deployment is currently running.

  Example: `exasol diag local` prints a JSON diagnostics snapshot for troubleshooting a local deployment.

- Added this changelog as the user-facing release history for Exasol Personal. Release candidates now have a single in-repo place where users can see which features, behavior changes, fixes, and breaking changes may affect them.

### Changed

- Established a consistent CLI output contract. Successful primary output stays on stdout (and is the only content on stdout under `--json`), while operational notices, prompts, and next-step guidance go to stderr. Next-step guidance (call-to-action) — such as the available-update hint and `info`'s "Next steps" — is shown on stderr for text output whether or not the session is interactive, so agents and scripts driving the CLI still receive it; it is suppressed under `--json`, where consumers branch on structured state instead of prose.

  As part of this, `exasol config set` and `exasol config reset` now print the effective configuration to stdout (previously stderr), and `exasol cache unlock` reports its confirmation on stderr.

- Improved README guidance to emphasize local deployment as the fastest way to try Exasol Personal.

- Improved local deployment error reporting: when the local database endpoint cannot be reached and every forwarded port is unreachable, connect/start/stop now report a clearer network-wide reachability error instead of a generic failure.

- Improved the installer script output with clearer getting-started guidance, PATH setup instructions, and platform-specific next steps.

- Clarified in the README where the launcher (`exasol`) is installed and that its directory must be on your `PATH`, via a dedicated "Install the Launcher" section.

### Fixed

- Fixed local install and start operations to fail within 30 seconds when the database does not accept connections, retaining the latest connection failure and applicable reachability guidance.

- Fixed the personal installer script so it remains compatible with POSIX shell environments.

- Fixed `exasol connect` so `CREATE SCRIPT` / `CREATE FUNCTION` definitions terminate on a line containing only `/` (the EXAplus rule) instead of the first `;`. UDF bodies that contain semicolons (for example Java and R) now parse and run correctly through `-c`, `-f`, and interactive input.

  Example: `exasol connect -f create_udf.sql` no longer fails with `syntax error, unexpected '}'` when the script body contains semicolons.

- Fixed local deployments getting stuck in `operation_in_progress` when a Start or Stop operation failed; the interruption is now recorded so the deployment can be operated on again.

- Fixed `exasol connect` mis-parsing a script definition that follows another `CREATE` statement in the same input. A leading statement such as `CREATE SCHEMA s;` was joined with the statements after it and sent as one, failing with `syntax error ... expecting END_OF_INPUT_`.

  Example: a file containing `CREATE SCHEMA IF NOT EXISTS s;`, `OPEN SCHEMA s;` and a `CREATE ... SCRIPT ... /` definition now runs all three statements instead of failing on line 2.

### Breaking Changes

- None.

## 2.1.0 - 2026-07-09

### Added

- Added support for external preset sources. Presets can now be resolved through the runtime artifact system from local files, HTTP sources, and Git repositories, including SSH-backed repositories and zip archives.

  Example: `exasol install https://github.com/org/exasol-preset.git@v1.0.0` lets users install from a preset repository instead of only using bundled presets.

- Added lifecycle JSON ready signals for automation around deployment start and stop commands.

  Example: `exasol start --json` gives scripts a machine-readable readiness signal instead of requiring them to scrape human-oriented terminal output.

- Added Azure support to the deployment cleanup tooling.

- Surfaced the local preset and quick-start path in top-level help so users can discover the fastest local deployment flow earlier.

  Example: `exasol --help` now points users toward the local deployment path instead of requiring them to find it in deeper command help.

### Changed

- Improved blocked-deployment recovery guidance across install, deploy, connect, start, and stop flows so users get more actionable next steps when local state prevents an operation.

- Changed the release workflow to publish from explicit, pre-pushed tags instead of creating tags inside the release workflow.

### Fixed

- Fixed `exasol config set` error handling so invalid deployment-directory state is reported with the standard not-a-deployment-directory guidance.

- Suppressed the database version banner for non-interactive `connect` usage, keeping scripted output cleaner.

- Made lifecycle commands idempotent for repeated start and stop operations.

- Fixed deployment compatibility checks to use the stable release baseline.

### Breaking Changes

- None.

## 2.0.0 - 2026-07-06

### Added

- Added local Exasol deployments for macOS through the local VM runtime. Users can run a local database with the local preset, and the launcher manages the local runtime, deployment share, memory defaults, port overrides, and recovery after improper VM shutdown.

  Example: `exasol install local` starts the local setup flow on supported macOS hosts.

- Added the default deployment directory flow and safe reuse of deployment directories. Users can run common commands without repeatedly passing a deployment directory, while the launcher protects existing state from incompatible preset changes.

  Example: after installing once, `exasol status` uses the default deployment directory when run outside another deployment directory.

- Added STACKIT as a supported cloud infrastructure provider, including account setup documentation and cleanup support.

- Added non-interactive SQL execution and richer output formats to `exasol connect`: inline commands with `-c`, file execution with `-f`, JSON output, CSV output, and standardized JSON results for multi-statement invocations and SQL errors.

  Example: `exasol connect --json -c "SELECT 1"` produces machine-readable output suitable for scripts and agent workflows.

- Added runtime artifact management so OpenTofu and runtime resources can be downloaded on demand and reused through a per-user cache. New cache commands and diagnostics help users inspect and clean cached artifacts.

  Example: `exasol cache list` shows downloaded runtime artifacts, and `exasol diag cache` checks cache health.

- Added improved `exasol info` guidance and JSON output so users can more easily find connection details and next steps.

  Example: `exasol info --json` returns connection details in a script-friendly format.

### Changed

- Moved OpenTofu resolution to runtime instead of requiring platform-specific OpenTofu binaries to be embedded in every launcher build.

- Updated cloud deployment defaults and refactored preset/backend handling so infrastructure resources are resolved more consistently.

- Updated README and help text around local deployment, system requirements, limitations, and Exasol Personal positioning.

- Changed local deployment key handling to use EdDSA keys and OpenSSH-compatible connection keys.

### Fixed

- Fixed large SQL result retrieval so result sets larger than 1,000 rows are fetched correctly.

- Fixed `exasol info` for stopped deployments that no longer have a reachable host.

- Fixed diagnostic logs leaking into default command output.

- Fixed typed JSON output preservation for `exasol connect`.

- Fixed launcher update checks to compare versions semantically.

- Fixed help output for preset-specific CLI arguments.

- Fixed Azure bootstrap blob upload from the deploying client and improved cleanup reliability for Exoscale and STACKIT resources.

### Breaking Changes

- None.
