# Manage sidecars

Sidecars run alongside the database on a local deployment's host.
The built-in catalog
provides templates; each deployment owns its saved definitions. Use the
catalog names reported by your launcher:

```bash
exasol sidecar list
exasol sidecar enable <name> [--no-wait] [--ports <port-name>:<host-port>,...]
exasol sidecar status [name]
exasol sidecar disable <name> [--remove]
exasol sidecar config get <name> [ports]
exasol sidecar config set <name> --ports <port-name>:<host-port>,...
exasol sidecar config reset <name> ports
```

Each command accepts `--deployment <name>` or `--deployment-dir <path>` and
`--json`. `list` also answers without a deployment, reporting the catalog with
the architecture support of the machine you run it on. Against a deployment
that cannot run sidecars, every entry reports `supported: false` and says why.
`status` rejects a name that is neither saved, in the catalog, nor associated
with an unresolved operation failure. JSON status includes `name`, `enabled`,
`running`, `state`, `exitCode`, `health`, `restartRequired`, `endpoints`, and
`healthError` and `error` when available. Each endpoint carries `ip` and
`port`, and a `url` when its port declares an application protocol. `state`
describes the container process; `health` describes whether the service inside
it is serving, as described in [Readiness and health](#readiness-and-health).
Without a name, `status` reports every saved sidecar, enabled or disabled, and
its JSON output is an array of those same entries. `exasol info` also lists
every saved sidecar with its enablement and endpoints, read from the saved
definitions without inspecting containers; its JSON output carries them as a
`sidecars` array of `name`, `enabled`, and `endpoints`, plus `error` for an
invalid file.

Sidecars use the deployment's [container engine](local-deployment.md#container-engine)
on Linux and Windows, and the local VM on macOS. macOS publication requires a runner with live-forwarding support.

## Enablement and lifecycle

Disabling a sidecar stops it and keeps its saved definition with
`enabled: false`, so enabling it again restores your edits, such as a changed
host port. To return a catalog sidecar to its template, remove the definition:

```bash
exasol sidecar disable <name> --remove
exasol sidecar enable <name>
```

Enable and both forms of disable are idempotent. Repeating a disable reports
that there is nothing to remove (`nothingToRemove: true` in JSON).
Enable on an initialized or stopped
deployment records intent for the next deploy or start. Enable on a running
deployment starts the selected sidecar on each host. Some existing local
deployments report `restartRequired: true`; run `exasol stop` followed by
`exasol start` to restart the deployment and start the enabled sidecars.

`exasol start` reconciles saved definitions even when the database is already
running. It keeps unchanged running sidecars, recreates changed or missing
containers, and removes containers whose definitions were deleted or disabled.
Services handle their own connection retries while the database starts.

`exasol stop` removes disposable sidecar containers while retaining definitions.
`exasol destroy` removes owned containers and the deployment network. Failures
are reported separately from database state; a start that leaves the database
running still prints its connection instructions. Fix the reported problem and
retry enable or start. A failed disable can be retried to finish cleanup.
Failures identify the affected host and sidecar. Other hosts are still
reconciled, and retries use the same deployment-wide saved definition.

`exasol sidecar disable <name>` accepts user-added or renamed saved files.
It also retries cleanup when the sidecar has no saved file but an unresolved
cleanup failure remains recorded.
`exasol start` retries removal of owned containers absent from desired state.
Cleanup requires a reachable host and leaves the database deployment intact.

Status queries current runtime state and endpoints. Its per-host
`reconciliation` is `complete` when the running container matches the saved
definition and published mappings, or when required cleanup is complete.
It is `pending` when changes remain and `unknown` when inspection cannot
verify the outcome. A stopped database requires sidecar cleanup even if its
container host remains available.

The launcher stores unresolved operation failures in `sidecars-state.json`.
Status clears a recorded failure only after verifying the desired outcome.
`lastOperationError` reports any retained failure; `error` reports a current
inspection failure. Status updates these records while leaving containers,
forwards, and saved definitions untouched. Use enable, disable, or start to
apply pending changes. Successful operations also clear their recorded error.

## Host ports

Enable saves a concrete host port for each published port of a catalog
template. Selection tries the template's `hostPort` first, scans upward through
65535, and wraps to 1024, the order the database uses for automatic ports. The
selected port is free on every loopback address of `localhost` and differs
from the host ports saved for the database and the deployment's other
sidecars. Automatic database ports also skip host ports saved for sidecars,
and an explicit database port saved for a sidecar is rejected.

`--ports` saves host ports exactly. Each comma-separated entry names a
published port, and unlisted ports keep their saved host ports. A published
port without a `name` always keeps its saved host port. Enable with `--ports`
also updates an already-enabled sidecar:

```bash
exasol sidecar enable mcp --ports mcp:14896
exasol sidecar config set mcp --ports mcp:14897
```

`list` and `config get` report host ports as `<port-name>:<host-port>`
entries; `list` shows the catalog's before the sidecar is enabled.
`config reset <name> ports` (or `--all`) selects free host ports again,
starting at the catalog template's host port, or at the saved one when the
catalog no longer offers that sidecar or port. A port the running sidecar
already publishes counts as free.

A change to an enabled sidecar applies immediately on a running deployment.
`config set` and `config reset` return without waiting for the sidecar to
serve; `status` reports its health. A stopped deployment publishes the new
port on the next start, and the command says so. When another process holds a
saved host port, the command fails, keeps the saved port, and suggests these
commands:

```bash
exasol sidecar config set <name> --ports <port-name>:<available-port>
exasol sidecar config reset <name> ports
```

## Edit deployment configuration

The launcher saves each sidecar in its own file,
`<deployment-dir>/sidecars/<name>.yaml`, and accepts user edits. The saved
definitions are authoritative. Re-enabling a name preserves those edits, and
catalog upgrades affect newly enabled entries. This is
`sidecars/example.yaml`:

```yaml
enabled: true
container:
  image: registry.example.org/service:1
  imagePullPolicy: IfNotPresent
  restartPolicy: Always
  ports:
    - containerPort: 8080
      hostPort: 18080
      hostIP: 127.0.0.1
  env:
    - name: EXASOL_DB_HOST
      valueFrom:
        secretKeyRef:
          name: exasol-database
          key: host
    - name: EXASOL_DB_PASSWORD
      valueFrom:
        secretKeyRef:
          name: exasol-database
          key: password
```

The example illustrates the schema. Use the concrete image supplied by a
catalog template for your service, then apply edits with `exasol start`.

The file name without `.yaml` names the sidecar and its container. It must be
a DNS label other than `database`. A `name` inside `container` is accepted
when it repeats the file name, and reported as an error when it differs.
Files whose names begin with `.` and files without the `.yaml` extension are
ignored.

Each file is validated on its own. An invalid file fails commands that name its
sidecar, with an error naming the file and field, for example
`sidecars/example.yaml: container.restartPolicy`; `disable --remove` deletes the
file instead. `status`, `exasol info`, and, for a catalog name, `list` report
the sidecar as `invalid` with its error. Other sidecars keep working, and
`exasol start` leaves the container of an invalid file as it is and reports the
sidecar as failed until the file is fixed.

Deployments created by earlier launcher versions keep their definitions in
`sidecars.yaml`. The first command that changes the deployment or reports
sidecar status moves each entry to its own file and deletes `sidecars.yaml`,
leaving running sidecars in place.

`enabled` beside `container` records whether the sidecar runs. Enable writes
`enabled: true` and disable writes `enabled: false`. An entry without the field
is enabled. Set it by hand and run `exasol start` to apply the change.

Supported fields follow the Kubernetes Container shape:

| Field | Supported values |
| --- | --- |
| `name` | The sidecar's file name; a DNS label, with `database` reserved |
| `image` | Concrete image reference |
| `imagePullPolicy` | `Always`, `IfNotPresent`, `Never` |
| `command`, `args` | Entrypoint and argument arrays |
| `workingDir` | Container working directory |
| `env` | `name`, literal `value`, or `valueFrom.secretKeyRef` |
| `ports` | `name`, `containerPort`, `hostPort`, `hostIP`, `protocol: TCP` |
| `restartPolicy` | `Always`, `OnFailure`, `Never` |
| `readinessProbe` | See [Readiness and health](#readiness-and-health) |
| `volumeMounts` | `name` of a volume, absolute `mountPath` without `:` or `,`, `readOnly` |

`volumes` beside `container` declares the volumes its mounts name, as a
Kubernetes pod does. Each volume has a `name` and a `secret` with `secretName`,
optional `items` of `key` and a relative `path` with `/` separators, and
`optional`. See [Database connection values](#database-connection-values).

The default restart policy is `Always`. Explicit stop and disable take
precedence over process restart. Individual Container restart policies require
compatible Kubernetes feature support if these definitions are later used
with Kubernetes.

An untagged image or `latest` tag defaults to `Always`; other tags and digests
default to `IfNotPresent`. Omitted command and arguments retain image defaults.
Unsupported fields and invalid values produce an error with their location.

## Readiness and health

A container's `readinessProbe` tells the launcher how to check that its service
works. The probe declares one handler:

| Handler | Succeeds when |
| --- | --- |
| `exec.command` | The command, run inside the container, exits with status 0 |
| `httpGet` with `port`, `path`, `scheme` | `GET` answers with a status from 200 through 399 |
| `tcpSocket` with `port` | A TCP connection is accepted |

An `httpGet` or `tcpSocket` port is a container port number or port name with
a `hostPort`, because the launcher connects to its published loopback address.
`path` defaults to `/` and `scheme` to `HTTP`; `HTTPS` skips certificate
verification. An `exec` command can check any port from inside the container.

```yaml
      readinessProbe:
        httpGet:
          port: http
          path: /health
        periodSeconds: 10
        failureThreshold: 6
```

The launcher runs the probe whenever status or enable inspects a running
sidecar. `timeoutSeconds` (default 1) limits each attempt. Status reports the
result as `health`:

- `starting` until `initialDelaySeconds` (default 0) has passed since the
  container started, and while the probe fails within its startup window of
  `initialDelaySeconds + periodSeconds × failureThreshold` (`periodSeconds`
  defaults to 10 and `failureThreshold` to 3).
- `serving` when the probe succeeds.
- `failing` when the probe fails after its startup window.

`healthError` reports the cause of the latest probe failure. `health` is empty
for a stopped sidecar or one without a probe. A failing probe leaves the
container running; `restartPolicy` governs process exit. Editing the probe
applies on the next status and keeps the container.

`exasol sidecar enable` waits while a sidecar is `starting`, up to its probe's
startup window, then reports the result. A sidecar that is still starting or
failing gets a call to action to check `exasol sidecar status <name>`. Use
`--no-wait` to return as soon as the container runs. The MCP catalog entry
declares a readiness probe on its `/health` path.

## Database connection values

The launcher resolves the `exasol-database` source at container creation:

| Key | Runtime value |
| --- | --- |
| `host` | `database` |
| `port` | The deployment's internal SQL port |
| `username` | Saved database connection username |
| `password` | Saved database password |

A definition receives these values in one of two ways, and saved definitions
retain the reference either way; resolved credentials are supplied at runtime.

- As files, through a secret volume. The launcher writes each item to a file
  in the deployment directory and mounts it read-only below the mount path,
  readable by any user in the container. Like Kubernetes secret volumes, the
  mount is read-only whatever `readOnly` says. Without `items`, every key
  becomes a file named after it. Use this for the password whenever the application can read it
  from a file, because the values stay out of the container's configuration
  and `podman inspect` or `docker inspect` does not show them.
- As environment variables, through `env[].valueFrom.secretKeyRef`. The
  container's configuration holds these values, so inspecting the container
  shows them, including the password.

```yaml
    container:
      env:
        - name: DB_PASSWORD_FILE
          value: /run/exasol-database/password
      volumeMounts:
        - name: database
          mountPath: /run/exasol-database
          readOnly: true
    volumes:
      - name: database
        secret:
          secretName: exasol-database
          items:
            - key: password
              path: password
```

An unavailable required reference or item fails startup. `optional: true` on
`secretKeyRef` omits an unavailable variable, and on a volume's `secret` omits
unavailable items.

A sidecar enabled from a catalog template keeps the definition it was saved
with. To adopt a template that has moved its password to a file, remove the
saved definition and enable the sidecar again, which also resets edits such as
host ports:

```bash
exasol sidecar disable <name> --remove
exasol sidecar enable <name>
```

Removing a password reference or volume from a saved definition takes effect
at the next reconciliation. Changing a database connection value, such as the
password, replaces the running services that use it on the next
reconciliation.

Command and argument strings expand `$(NAME)` from the container environment.
Literal environment values can refer to earlier entries. `$$` escapes a dollar
sign, and unresolved references remain literal. Expanding a password into
command, arguments, or literal values places it in the container's
configuration, and expanding it into application output exposes it to that
application; choose those settings with care. Launcher diagnostics withhold
injected passwords and keep other values legible.

## Networking

Local services share the
[deployment bridge](local-deployment.md#deployment-network).
The database uses the DNS name `database`; each sidecar uses its saved name.
These names resolve inside that deployment's network.

`containerPort` alone declares an internal service port. A positive `hostPort`
publishes it on the requested loopback `hostIP`, defaulting to `127.0.0.1`.
Status reports the effective IP and port. A sidecar that fails to start names
the cause and points at `exasol sidecar status <name>`, which reports the full
diagnosis.

### Connection URLs

A port that speaks an application protocol declares it in an `endpoints` list
beside the sidecar's `container`, naming one of that container's ports. This
is `sidecars/mcp.yaml`:

```yaml
container:
  image: docker.io/exasol/mcp-server:2.2.0
  ports:
    - name: mcp
      containerPort: 4896
      hostPort: 4896
endpoints:
  - port: mcp
    scheme: http
    path: /mcp
```

Status then reports the complete URL, built from the address the port is
actually published on. An edited scheme or path takes effect on the next
`status`, without restarting the sidecar. A port with no declaration reports
only its host and port.

## MCP server

The catalog includes the official Exasol MCP server for local deployments. Manage it with
`exasol mcp`, as described in [Connect an AI agent](ai-agents.md).
