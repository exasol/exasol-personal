# Preset development

This document describes what a developer needs to know to add or modify a
preset. It complements the high-level [Architecture](architecture.md) and the
terminology in the [Glossary](glossary.md).

## What a preset is

A preset is a directory that contributes part of a deployment. A deployment
runs one or more presets in the order the user gives them. A cloud preset
typically provisions nodes, and an installation preset such as `ubuntu`
installs Exasol on them. Both use the same format.

A preset directory holds:

- `preset.yaml`: the manifest.
- `preset.star`: an optional [Starlark](https://github.com/bazelbuild/starlark)
  script with lifecycle functions.
- `resources.yaml`: optional [preset-owned resources](#preset-owned-resources).
- `files/`: optional content merged into the deployment.
- Any other content the script uses, such as OpenTofu configuration or node
  scripts.

A preset without a script is still useful. It can contribute only `files/`,
declare only variables, or bundle other presets through `dependencies`.

A preset script runs local commands with the same trust as the OpenTofu code a
preset ships. Use only presets from sources you trust.

## Manifest

`preset.yaml` accepts these keys. All of them are optional.

- `name` and `description`: shown in help and `exasol presets list`.
- `compatibility.provides` and `compatibility.requires`: capability names.
  `init` fails when a preset requires a capability that no other preset of the
  deployment provides.
- `variables`: map of variable name to definition, see
  [Variables](#variables).
- `dependencies`: resource names of presets or content this preset needs, see
  [Dependencies](#dependencies).
- `defaults`: presets that complete this preset when a user selects it alone.
  The built-in cloud presets list `ubuntu`, so `exasol install aws` runs `aws`
  and then `ubuntu`. When a user selects more than one preset, the launcher
  runs exactly the selected presets.
- `databaseConnection.allowAllNodes`: see
  [Database connection support](#database-connection-support).

A preset name comes from its location: the built-in name, the last path
segment of a local path, or the last subpath segment or repository or archive
name of an external source. A dependency's name is its resource name. Two
presets with the same name fail `init`.

## Variables

Each variable definition has a `description`, a `type` (`string`, `bool` or
`number`) and a scalar `default`. `platforms` optionally lists the host
operating systems the variable applies to, using the values of `host.os`. On
other hosts the launcher exposes no flag for the variable and the script
receives no value.

The launcher exposes every variable as a CLI flag on `init`, `install` and
`config set`, validates and persists the values, and shows them in `info` and
`config get`. A flag keeps its plain name, such as `--cluster-size`, while
only one selected preset declares the variable. When presets share a variable
name, each of those flags is prefixed with the preset name and a dot, such as
`--aws.cluster-size`. Scripts always read the plain name from `ctx.vars`.

## Lifecycle functions

A script may define `prepare`, `init`, `deploy`, `install`, `start`, `stop` and
`destroy`. Each takes a `ctx` argument. An undefined function does nothing for
that preset. Each operation runs one function across all presets before it
moves on to the next:

| Command | Functions |
|---|---|
| `init`, `config set`, `config reset` | `init` |
| `deploy` | `prepare`, then `deploy`, then `install` |
| `start` | `prepare`, then `start` |
| `stop` | `stop`, in reverse preset order |
| `destroy` | `destroy`, in reverse preset order |

Teardown runs in reverse order, so a later preset can still reach the nodes an
earlier preset created.

- `prepare` satisfies host prerequisites, such as an installed container engine
  or provider credentials. It runs before the launcher records an operation as
  in progress, so a failed prerequisite leaves the deployment retryable.
- `init` generates files from the current variable values. It runs again when
  the configuration changes.
- Lifecycle functions should be idempotent. A failed operation is recovered by
  running it again.

`ctx` carries:

- `ctx.vars`: the preset's variable values.
- `ctx.deployment`: `id`, `cluster_identity`, `created_at` and
  `version_check_url`.

## Primitives

Scripts load primitives with `load("@launcher", ...)`:

| Name | Purpose |
|---|---|
| `run` | Run a local command |
| `node` | `node.exec` runs a command or preset file on nodes matching a glob |
| `tofu` | `init`, `apply`, `refresh`, `destroy`, `outputs` and `write_vars` on the OpenTofu configuration in the preset directory |
| `local` | The local runtime: `configure`, `prepare`, `deploy`, `start`, `stop` and `destroy` |
| `resource` | `resource(name)` returns the local path of a resolved resource |
| `deployment` | Node details, secrets and named commands |
| `files` | `files.write` writes a file inside the running preset |
| `json` | Encode and decode JSON |
| `wait` | `wait.until(predicate, every, timeout)` |
| `log` | `log.info`, `log.warn` and `log.match` |
| `host` | `host.os` and `host.arch` |
| `path` | Platform-independent path joining |

Local commands:

- A command is a list of arguments run without a shell. `shell = True` runs a
  string through the platform shell, which batch files on Windows require.
- Child processes inherit the launcher's environment, which carries provider
  credentials. `env` adds variables, and `cwd` sets the working directory.
- A failing command fails the lifecycle function. `check = False` returns the
  exit code, standard output and standard error instead.
- `log` takes entries from `log.match(regex, message, level)`. A matching line
  is reported with the message, which can use capture groups such as `$1`. The
  exit code alone decides whether the command fails.

`fail(message)` aborts a function with a script-defined error. An interrupt
stops the running command and OpenTofu, and the launcher records the
interrupted operation. Script output masks every known password and every
sensitive OpenTofu output.

### Shared libraries

The launcher ships lifecycle libraries that presets load:

```python
load("@launcher//tofu.star", "deploy", "start", "stop", "destroy")
```

`@launcher//tofu.star` drives an OpenTofu configuration in the preset
directory. It passes the variables to OpenTofu, together with
`deployment_id`, `cluster_identity` and `deployment_created_at`. The
configuration declares a `power_state` variable for `start` and `stop`, and
publishes its nodes and secrets through `nodes` and `secrets` outputs.
`tofu.write_vars` generates the OpenTofu `variable` declarations, so the
manifest is the only place that declares a variable.

`@launcher//local.star` runs the database in the local runtime. Its `init`
calls `local.configure`, which validates the local settings, resolves
automatic ports, and saves the resolved values as the preset's variables.

A preset overrides one function by defining it and loading the rest.

## Dependencies

`dependencies` lists resource names. Each name resolves through the preset's
resource layer and must resolve to a directory. The launcher copies each
dependency into the deployment and runs it before its dependent. A shared
dependency runs once, and a cycle fails `init`.

A dependency follows the preset format with every file optional. It can carry
its own manifest and script, or only content such as an OpenTofu module or a
Starlark library:

- `load("@<name>//<file>", ...)` loads code from a declared dependency.
- An OpenTofu configuration uses a dependency as a module through its
  directory in the deployment, such as `source = "../<name>"`.

## Merged files

Before every deploy, the launcher merges each preset's `files/` directory into
the deployment's `files/` directory, in preset order. A later preset's file
replaces an earlier one at the same path. The launcher does not interpret the
merged tree. The built-in presets use these conventions:

- `files/root/` is a filesystem overlay for the nodes. A file at
  `files/root/<path>` is written to `/<path>` on every node.
- `files/cloudconf/` holds cloud-init parts, applied in lexicographic order.

A script writes generated files into its own `files/` directory during
`init`. For example, `ubuntu` writes its resolved variables to an
installation configuration file under `files/root/`.

Cloud presets embed the merged cloud-init parts in each node's user data and
upload the overlay as described in the bootstrap asset distribution behavior.
They also write deployment-wide and per-node metadata files that installation
scripts read on the nodes. The node named `n11` is the primary node, and
`ubuntu` uses it to coordinate the cluster.

## Deployment information

Scripts publish what the launcher needs to reach the deployment:

- `deployment.set_node(name, ...)` adds or updates one node's details. The
  launcher validates them and writes them right away, so later presets and
  commands see them. `deployment.nodes()` and `deployment.node(name)` read
  them.
- `deployment.set_secrets(...)` stores the database and Admin UI passwords,
  and `deployment.secrets()` reads them.
- `deployment.set_command(name, node, argv, tty)` publishes a named command
  that runs over the node's access. `exasol shell container` runs the command
  named `container`.

Node details use the field names of `deployment.json`, so OpenTofu outputs pass
through unchanged. A node includes its addresses, database and Admin UI ports,
TLS certificate and access.

### Node access

Node access is data on a node with an explicit `kind`:

- `ssh`: `user`, `port` and a `keyFile` relative to the deployment directory.
  The launcher connects with its built-in SSH client.
- `command`: an executable given as a `resource` name or an `executable` path,
  with `shell` arguments for an interactive session and `exec` arguments placed
  before a command. A resource name resolves each time the access is used.

`exasol shell host`, named commands and `node.exec` use the published access.
A node without access reports shells and node commands as unsupported.

## Database connection support

A preset can declare `databaseConnection.allowAllNodes: true` when its
installed license permits logins on every database node. An omitted or false
value keeps the saved primary connection. Keep this declaration consistent with
the license the preset installs.

The declaration describes login permission. Actual node exposure comes from
the published node details: `publicIp` identifies a node's public address, and
`database.dbPort` gives its client-facing database port. Publish those values
only for the database endpoints a deployment exposes. A node may keep a public
IP for SSH while omitting `database.dbPort` when its database port is private.
The launcher combines the declaration with the published nodes whenever it
resolves connection information.

Only the exposed subset is used for multi-node connections and graphical-client
instructions. For known nodes without public endpoints, `info --json` reports
an empty `connection.endpoints` array and `connect` explains that endpoint
information is required.

The bundled cloud presets use one public database port and a shared TLS
certificate across nodes. The driver requires a shared port among the selected
endpoints and verifies connections with the stored fingerprint.

## External preset sources

In addition to built-in preset names and local filesystem paths, the launcher
accepts external URIs as preset arguments.

### Source classification

The launcher classifies a preset argument as external when it begins with a
URI scheme:

| Pattern | Classification |
|---|---|
| `file:///path` | Local directory or archive |
| `https://host/repo.git` | Git repository |
| `http://host/repo.git` | Git repository |
| `git://host/repo.git` | Git repository |
| `git@host:path.git` | Git repository via SSH |
| `git+https://host/repo`, `git+http://host/repo`, `git+ssh://user@host/repo`, `git+file:///path` | Git repository, with or without a `.git` suffix |
| `https://host/archive.tar.gz` | Remote archive |
| `http://host/archive.tar.gz` | Remote archive |

An argument without a URI scheme is a built-in preset name. A local directory
is written as a path, such as `./my-preset` or `/home/user/my-preset`, so a
bare name never refers to a directory.

### Git repositories

Specify a git repository by its URL. Append `@branch-or-tag` to clone a
specific ref:

```bash
exasol install https://github.com/org/my-preset.git
exasol install https://github.com/org/my-preset.git@v2.1
exasol install git@github.com:org/my-preset.git@main
```

**Ref resolution**: before cloning, the launcher lists the remote references to
resolve the ref to a commit hash. The commit hash is the cache identity: clones
at the same commit are reused, and a new commit triggers a fresh shallow clone.

**SSH authentication**: `git@` and `git+ssh://` URLs authenticate through the
SSH agent (`SSH_AUTH_SOCK`). Without a running SSH agent, the launcher returns
an error.

**`@ref` syntax**: refs can be branch names, tag names, or full commit SHAs,
appended after the last `@`. For SCP-style `git@` URLs the ref follows the
repository path (for example `git@github.com:org/repo.git@main`). A ref is
only meaningful on a git source. An `@` in any other URI stays part of the
location, so `https://example.com/preset.tar.gz@v1` is fetched under that
exact name.

### Selecting a preset from a subdirectory

External preset URIs accept an optional `#<subpath>` fragment that selects a
subdirectory within the resolved source. This points at a preset inside a
repository of related presets.

```bash
# Git repository at HEAD, preset in a subdirectory
exasol install https://github.com/org/presets.git#cloud/aws

# Git repository at a tag, combined with a subdirectory
exasol install https://github.com/org/presets.git@v1.2#cloud/aws

# Local archive containing multiple presets
exasol install file:///tmp/presets.tar.gz#cloud/aws

# Remote archive containing multiple presets
exasol install https://example.com/presets.tar.gz#cloud/azure
```

The fragment is supported on:

- Git repositories (any supported scheme).
- Remote archives (`http://`, `https://`) ending in `.tar.gz`, `.tgz`, or
  `.zip`.
- Local archives (`file://`) ending in `.tar.gz`, `.tgz`, or `.zip`.
- Local directories (`file://`). Pointing the URI at the subdirectory directly
  is usually clearer, but the fragment is accepted for symmetry.

When a URI includes both `@ref` and `#subpath`, the ref comes first:
`repo.git@v1#subpath`. Path traversal segments (`..`) in the subpath are
rejected. Every subpath of one repository or archive shares a single cached
copy.

Quote URLs on the command line so the shell does not treat `#` as the start of
a comment:

```bash
exasol install "https://github.com/org/presets.git@v1#cloud/aws"
```

### Remote archives

An `https://` or `http://` URL ending in a recognized archive extension is a
remote archive:

```bash
exasol install https://example.com/preset-v1.0.tar.gz
exasol install https://example.com/preset.zip
```

No checksum is supplied at the CLI level, so the archive is cached as
described in [Caching behavior](#caching-behavior): a server that sends a
strong `ETag` lets the launcher reuse the cached copy until the entity tag
changes.

Supported archive formats: `.tar.gz`, `.tgz`, `.zip`.

### Local paths via `file://`

Use `file://` to reference a local directory or archive with an explicit URI
rather than a bare path:

```bash
exasol install file:///home/user/my-preset-dir     # directory, used directly
exasol install file:///home/user/preset.tar.gz     # archive, re-extracted when it changes
```

A `file://` URI pointing to a regular file that is not a supported archive
format returns an error.

### Caching behavior

Every source states what identifies its content before any transfer, and the
cache reuses an entry while that identity is unchanged. Extraction and subpath
selection are views on one cached copy, not identities of their own.

| Source kind | Cache identity | Re-fetch policy |
|---|---|---|
| Git repository | Commit hash | Cached per commit; re-cloned on new commit |
| Container image | Registry digest | Cached per digest |
| Checksummed archive (static spec) | SHA-256 checksum | Cached; re-fetched only if checksum changes |
| No-checksum archive with a strong `ETag` | Location and entity tag | Cached; re-fetched when the entity tag changes |
| No-checksum archive without one | N/A | Always re-fetched |
| `file://` directory | N/A | Always used directly (no copy) |
| `file://` archive | Path, size, and modification time | Re-extracted when the file changes |

A deployment keeps its own copy of every preset, so a later change to the
source does not affect an existing deployment.

### Preset-owned resources

A preset can ship a `resources.yaml` beside its manifest to declare resources
of its own, using the same format the launcher uses for its own resources:

```yaml
tofu:
  extract: true
  artifact:
    linux/amd64:
      url: https://example.com/tofu-linux-amd64.tar.gz
      sha256: <checksum of that archive>
      subpath: tofu
my-tool:
  artifact:
    any:
      url: ./bin/my-tool
```

A preset's declarations apply while that preset's own functions run, and when
its dependencies resolve. They override launcher resources of the same name,
such as `tofu` or the local runtime images, and `resource(name)` resolves the
preset's own names. One preset never sees another's resources.

What applies to these declarations:

- A relative local `url` resolves against the preset's own directory.
- A `ref` selects a revision of a git repository, including a local one such as
  `url: ./repo` with `ref: v1`. A container image names its tag or digest in
  its reference instead.
- `sha256` is optional. A local path, a git repository, and a container image
  take none.
- `embed` and `glob` are build-time directives and are ignored with a warning.
- A `resources.yaml` that is not valid is ignored with a warning that names
  the problem.

### Troubleshooting

| Error or warning | Cause | Fix |
|---|---|---|
| `ref "X" not found` | Branch or tag does not exist in the remote | Check the ref name |
| `no SSH credentials available for ... (SSH agent not running)` | SSH agent is not running | Start the SSH agent (`eval $(ssh-agent)` and `ssh-add`) |
| `resource path must be a directory or a supported archive file` | `file://` URI points to a plain file | Use a directory or `.tar.gz` / `.tgz` / `.zip` archive |
| `resource "X" artifact "Y" must not define sha256 for a local source` | A `resources.yaml` entry declares a checksum for a local path | Remove the `sha256`; a local file is identified by its own state |
| `field ... not found in type` | A `resources.yaml` entry uses a field the launcher does not define | Check the field name against the schema above |
| `subpath ... must stay within cache entry` | Fragment (or `subpath`) contains `..` | Remove traversal segments; subpaths must stay inside the resolved source |
