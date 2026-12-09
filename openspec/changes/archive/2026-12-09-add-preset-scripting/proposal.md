## Why

Presets can only describe behavior that a built-in backend already implements.
A provider whose OpenTofu provider has no declarative power state, such as
Hetzner Cloud, needs its own start and stop commands, and today a preset has no
way to supply them. Installation behavior is limited to the remote exec and
local command steps of the `install:` list.

A scripting system lets a preset define its lifecycle in code, reuse shared
code and OpenTofu modules through the resource system, and combine with other
presets in a chosen order.

## What Changes

- Presets can ship a Starlark script (`preset.star`) that defines lifecycle
  functions: `prepare`, `init`, `deploy`, `install`, `start`, `stop` and
  `destroy`.
- Scripts call launcher primitives through `load("@launcher", ...)`: local
  commands, commands on deployment nodes, OpenTofu operations, resource
  resolution, deployment information, waiting and log matching. Whether a
  primitive is implemented in Go or Starlark is internal to the launcher.
- Built-in presets ship scripts that load shared lifecycle code. **BREAKING**:
  the manifest's `backend:` field and the built-in backend selection are
  replaced.
- **BREAKING**: the launcher ignores the `install:` list in `installation.yaml`.
- Infrastructure and installation presets become one preset kind. A deployment
  uses one or more presets, run in the order given. Teardown runs in reverse
  order.
- Presets declare variables in their YAML manifest for every preset kind. The
  launcher exposes them as CLI flags and passes the values to the script, which
  writes OpenTofu variables through a primitive. Flags that collide across
  presets are prefixed with the preset name and a dot (`--aws.cluster-size`).
- A preset's name comes from its location: the built-in name, the last path
  segment, or the last segment of a subpath. A dependency's name is its
  resource name.
- Presets declare dependencies on resource directories. Dependencies are copied
  into the deployment directory and run before their dependent. A dependency
  may carry a manifest and a script, or only content such as an OpenTofu module
  or a Starlark library. `load("@<name>//<file>")` loads code from a declared
  dependency.
- Each preset's `files/` directory is merged into a deployment-level `files/`
  directory before deploy, with later presets taking precedence. By convention,
  `files/root/` holds the node filesystem overlay and `files/cloudconf/` holds
  cloud-init parts.
- Scripts publish node details and node access through a function. Node access
  is data with an explicit kind (`ssh` or `command`). Host shells, the COS
  shell and commands on nodes use the published access.
- **BREAKING**: the deployment directory layout changes to one directory per
  preset under `presets/`, with the preset order recorded in launcher state.

## Capabilities

### New Capabilities

- `preset-scripting`: lifecycle functions in a preset script, the launcher
  primitives available to scripts, and script error handling.
- `preset-composition`: ordered presets, dependencies, merged `files/`
  directories and variable namespacing across presets.
- `node-access`: published node details and access modes used by shells and
  node commands.

### Modified Capabilities

- `preset-resource-layering`: resources are scoped to each preset's own
  functions instead of to the infrastructure and installation phases.
- `preset-contextual-help`: help describes any number of selected presets and
  their namespaced flags.
- `deployment-reconfiguration`: preset identity is persisted as an ordered list
  of presets.
- `bootstrap-asset-distribution`: provider presets upload the merged
  `files/root/` tree and embed the merged `files/cloudconf/` parts, which hold
  the files of every preset.

## Impact

- New dependency on `go.starlark.net`.
- `internal/deploy`: backend interface, backend registry and the deploy, start,
  stop and destroy flows move to script evaluation.
- `internal/presets` and `internal/config`: manifests, variables, install tasks
  and the deployment directory layout.
- `internal/task_runner`: regex logging and remote exec become primitives.
- `cmd/exasol`: preset arguments, variable flags and shell commands.
- All built-in presets under `assets/infrastructure` and `assets/installation`
  are rewritten to the new layout and scripts.
- User documentation and `doc/presets.md` describe the new preset format.
