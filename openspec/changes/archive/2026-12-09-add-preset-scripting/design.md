## Context

See proposal.md for motivation.

The launcher selects a Go backend (`tofu` or `local`) from the infrastructure
manifest. The backend implements the lifecycle, configuration, shells and host
preparation. After a deploy, the launcher runs the `install:` list from the
installation manifest through the task runner. The launcher owns the workflow
state machine, locking, interrupt handling and `status`. Preset resource
layering already scopes resources to the preset being evaluated.

Today an infrastructure preset finds the installation preset's files through a
path convention (`installation_preset_dir`), and OpenTofu presets write
`deployment.json` through `outputs.tf`.

This change is a proof of concept. Breaking changes to presets and deployment
directories are accepted.

## Goals / Non-Goals

**Goals:**

- One execution model for every preset: an optional script plus launcher
  primitives.
- Built-in presets expressed with the same model as external presets.
- Presets that combine in any number and order, with explicit data exchange
  between them.

**Non-Goals:**

- Migration of existing deployment directories or external presets.
- Sandboxing scripts. A preset script has the same trust as the OpenTofu code
  a preset already ships.
- A `status` function. The launcher's workflow state and database probe stay
  the source of status.
- A generic host-change approval primitive. Host preparation for local
  deployments wraps the existing Go code.

## Decisions

### Preset format

A preset directory holds:

- `preset.yaml`: `name`, `description`, `compatibility`, `variables`,
  `dependencies` and `defaults`. It replaces `infrastructure.yaml` and
  `installation.yaml`.
- `preset.star`: optional lifecycle functions.
- `resources.yaml`: optional resource layer, as today.
- `files/`: optional content merged into the deployment.
- Any other content the script uses, such as OpenTofu files.

A preset without a script is still useful: it can contribute only `files/`,
declare only variables, or bundle other presets through `dependencies`.

### Default presets

`defaults` lists the presets that complete a preset when a user selects it
alone. `exasol install aws` runs `aws` followed by the presets in its
`defaults`, such as `ubuntu`. When a user selects more than one preset, the
launcher runs exactly the selected presets, so `exasol install aws other`
replaces the default installation.

### Lifecycle functions and order

A script may define `prepare`, `init`, `deploy`, `install`, `start`, `stop` and
`destroy`, each taking `ctx`. An undefined function does nothing for that
preset.

Each operation runs one function across all presets before moving to the next:

```
init:     init*
deploy:   prepare* -> deploy* -> install*
start:    prepare* -> start*
stop:     stop*    (reverse order)
destroy:  destroy* (reverse order)
```

Teardown runs in reverse order so that a later preset can still reach the
nodes an earlier preset created.

`prepare` satisfies host prerequisites, such as installing a container engine
after approval or checking that provider credentials are set. The launcher runs
it before recording an operation in progress, so a declined or failed
prerequisite leaves the deployment in its previous state and retryable. Deploy
and start are separate flows, so each runs `prepare` itself.

The launcher keeps ownership of the workflow state machine, locking and
`status`. Scripts run inside the existing operations.

### Primitives

Scripts load primitives with `load("@launcher", ...)`. Each primitive is
implemented in Go or in Starlark. The choice is internal to the launcher.

| Module | Purpose |
|---|---|
| `run` | Local commands |
| `node` | Commands on deployment nodes, with node globs |
| `tofu` | `init`, `apply`, `destroy`, `refresh`, `outputs`, `write_vars` |
| `local` | Local runtime lifecycle: `configure`, `prepare`, `deploy`, `start`, `stop`, `destroy` |
| `resource` | `resource(name)` returns a resolved local path |
| `deployment` | Node details, secrets, node access, named commands |
| `wait` | `wait.until(predicate, every, timeout)` |
| `log` | `log.info`, `log.warn`, `log.match` |
| `host` | `host.os`, `host.arch` |
| `path` | Platform-independent path joining |

`tofu` is implemented in Go. OpenTofu must receive an interrupt and be waited
on, since stopping it mid-apply leaves a stale state lock. The Go module also
keeps the lockfile mode and the replay of buffered output on failure in one
place.

`local` wraps the existing local runtime in coarse operations. Podman
installation, the macOS VM runner, port publication and sidecars stay in Go.
The local preset calls `local.configure` from `init`, so it runs at `init`,
`config set` and `config reset`. It validates the settings, rejects a
container engine that differs from the one recorded at the first start,
resolves automatic ports around the ports sidecars use, and saves the resolved
values as the preset's variables. It also records in launcher state that the
deployment runs the local runtime, which enables MCP, sidecars and local
diagnostics for it.

The launcher ships shared lifecycle libraries, `@launcher//tofu.star` and
`@launcher//local.star`. A built-in cloud preset loads them:

```python
load("@launcher//tofu.star", "deploy", "start", "stop", "destroy")
```

A preset overrides one function by defining it and loading the rest. Loaded
names bind as globals of the loading file, so loaded functions count as the
preset's lifecycle functions.

OpenTofu primitives act on the configuration in the running preset's
directory, which the script thread identifies, so they take no `ctx`.

### Variables

Every preset declares variables in `preset.yaml`, using the schema installation
presets use today. The launcher exposes them as CLI flags, validates and
persists the values, and shows them in `info` and the config commands. The
script reads them from `ctx.vars`.

A variable may list the host platforms it applies to in `platforms`, using the
values of `host.os`. On other hosts the launcher exposes no flag for it and
the script receives no value. The local preset uses this for container engine
selection on Linux and VM sizing on macOS.

`tofu.write_vars(values)` writes the values and generates the matching
`variable` declarations as JSON, so the YAML manifest is the single
declaration of a variable.

A flag keeps its plain name (`--cluster-size`) while one preset declares the
variable. When presets collide on a name, each colliding flag is prefixed with
the preset name and a dot (`--aws.cluster-size`). The dot keeps the prefix
distinct from the variable name, because flag names already turn `_` into
`-`. Inside a script, `ctx.vars` uses the plain name.

### Dependencies

`preset.yaml` lists dependencies by resource name. Each name resolves through
the dependent's resource layer and must resolve to a directory. Executables and
data files resolve through `resource()` instead.

A dependency follows the preset format with every file optional. A dependency
with a script has its lifecycle functions run like any preset. A dependency
without a manifest or script is plain content, such as an OpenTofu module or a
Starlark library.

Dependencies are inserted before their dependent. A name that appears more
than once keeps its first position, and a cycle fails `init`. Expansion happens
once, at `init`. Later commands read the recorded list, so `destroy` runs the
code that `deploy` ran.

`load("@<name>//<file>")` resolves `<name>` only against the loading preset's
declared dependencies and `@launcher`. A Starlark `load` takes a string literal,
so the `@` form is the only way to name a module, and `resource()` covers every
other lookup.

An OpenTofu preset uses a dependency as a module through its directory in the
deployment:

```hcl
module "network" {
  source = "../hetzner-network"
}
```

### Deployment directory layout

```
deployment/
  <launcher state>        ordered presets: name, source, resolved identity
  presets/<name>/         one directory per preset and dependency
  files/                  merged from every preset's files/
  deployment.json
  secrets.json
```

Directory names are preset names, derived from the preset's location rather
than the cache directory:

| Source | Name |
|---|---|
| Built-in preset | Its built-in name |
| Local path or `file://` | Last path segment |
| Git or archive | Last subpath segment, or the repository or archive name without `.git`, the archive extension and `@ref` |
| Dependency | Its resource name |

Two presets with the same name fail `init`. The recorded list, not directory
order, defines the preset order.

### Merged files

Before every deploy, the launcher merges each preset's `files/` into the
deployment's `files/` in preset order. A later preset's file replaces an
earlier one at the same path. Running the merge before every deploy carries
reconfigured values to the nodes.

The launcher does not interpret the merged tree. By convention, `files/root/`
holds the node filesystem overlay and `files/cloudconf/` holds cloud-init
parts. A script writes generated files, such as resolved installation
variables, into its own preset's `files/` during `init`. Provider presets
upload and embed these merged directories as described in
`bootstrap-asset-distribution`.

### Deployment information

Scripts read node details with `deployment.nodes()` and
`deployment.node(name)`, which return fresh values on every call.
`deployment.set_node(name, ...)` adds or updates one node's details, validates
them against the deployment information contract and writes them atomically,
so later presets and commands see them right away. Node details and secrets
use the field names of `deployment.json` and `secrets.json`, so OpenTofu
presets pass values from `tofu.outputs()` through unchanged. Secrets use a
separate pair of functions.

Script output masks every password read from or written to `secrets.json` and
every OpenTofu output marked sensitive. Masking covers command output, `log`
messages, `print` and the output included in command errors.

### Node access

Node access is data on the node, with an explicit `kind`:

- `ssh`: `user`, `port` and `keyFile` relative to the deployment directory.
  The launcher connects with its Go SSH client.
- `command`: an executable given as a `resource` name or an `executable` path,
  plus `shell` arguments for an interactive session and `exec` arguments placed
  before a command. A resource name resolves when the access is used, so a
  cleared cache or an upgraded resource does not leave a stale path.

A node without access reports shells and node commands as unsupported. An
explicit `kind` gives an error that names an unknown mode, and lets modes share
fields.

`deployment.set_command(name, node, argv, tty)` publishes a named command,
which runs over the node's access. `exasol shell container` runs the command
named `container`, which the installation preset publishes for the COS shell. Host shells, named
commands and `node.exec` all use the published access, so commands on nodes
also work for local deployments.

### Local commands

- Commands are argument lists, run without a shell.
- `shell = True` runs a string through `sh -c` on Unix and `cmd /c` on
  Windows. Batch files require it.
- Executables come from `resource()`, which already selects per-platform
  artifacts.
- `host.os` and `host.arch` cover the remaining platform differences.
- Child processes inherit the launcher's environment, which carries provider
  credentials. `env` adds variables.
- An interrupt stops the child process.

### Log matching

Commands accept `log = [...]` with entries from
`log.match(regex, message, level = "info")`. The message uses capture groups
(`$1`). The regex compiles when the entry is created, so an invalid pattern at
module level fails when the script loads. A trailing `\r` is stripped before
matching. A matching `error` line is logged as an error, and the exit code
alone decides whether the command fails.

### Error handling

- A failing primitive raises, and the lifecycle function aborts. The launcher
  records the failure in the workflow state as it does today.
- `fail(message)` aborts with a script-defined error.
- `check = False` on a command returns `struct(code, stdout, stderr)` instead
  of raising.
- `wait.until` raises when its timeout expires.
- Lifecycle functions are idempotent. A failed operation is recovered by
  running it again, since Starlark has no `try` or `finally`.
- Primitives return the original Go error. Starlark's evaluation error unwraps
  to it, so existing `errors.As` checks and failure hints keep working.
- Users see the error message. The Starlark backtrace goes to the debug log.
- Cancelling the command context cancels the Starlark thread, and the launcher
  records the interrupted state.
- Sidecar failures are recorded by the `local` module separately from the
  database outcome and never abort a lifecycle function.

## Risks / Trade-offs

- [An external preset runs arbitrary local commands] → This matches the trust
  an OpenTofu `local-exec` already requires. Document it in the preset
  development guide.
- [Adding a preset can rename another preset's flag on collision] → Accepted
  for the proof of concept. Help shows the effective flag names.
- [Starlark threads are not safe for concurrent use] → Parallel node commands
  and output matching run in Go, and only results return to the script thread.
- [A script error during `destroy` leaves resources behind] → Dependencies are
  copied into the deployment and functions are idempotent, so `destroy` can be
  retried with the same code.
- [Merge precedence changes] → The later preset now wins a file conflict,
  where the infrastructure overlay won before. No built-in preset relies on a
  conflict.

## Migration Plan

Existing deployment directories and external presets are not migrated. Built-in
presets are rewritten to the new format in the same change.

## Open Questions

- The node access shape is tentative. The `kind` values and their fields may
  change during implementation.
