# Architecture

This document describes the high-level architecture, design philosophy, and technical decisions behind the Exasol Launcher. For implementation details, see the [Development Guide](development.md).

## Overview

The Exasol Launcher (`exasol`) is a command-line application that automates the deployment and management of Exasol Database on supported cloud and local infrastructure. It handles infrastructure provisioning, software installation, and provides database connectivity.

**What you'll find here:**
- Design philosophy and requirements
- Technical choices and rationale
- High-level application workflow
- Infrastructure approach
- Interfaces and integration points

**What's documented elsewhere:**
- [Main README](../README.md)
- [Development Guide](development.md)
- [Preset Development (contracts and schemas)](presets.md)
- [Deployment directory compatibility](deployment_compatibility.md)
- Built-in preset documentation (see the README in each preset directory, such
  as the [AWS preset README](../assets/presets/aws/README.md))
- [Exasol Documentation](https://docs.exasol.com/db/latest/home.htm)

## Implementation

- **Language:** Go 1.25+ (statically compiled, single binary)
- **Build System:** [Task](https://taskfile.dev/) for development automation
- **IaC Engine:** [OpenTofu](https://opentofu.org/) resolved at runtime through an embedded resource specification
- **Target Platforms:** Linux, macOS (Intel & ARM), Windows (Intel & ARM)

## Design Philosophy

### Core Principles

**Simplicity**
- Minimal configuration required from users
- Sensible defaults for all parameters
- Single command to go from zero to running database

**Transparency**
- Surface operational details (IP addresses, connection strings) to users
- State and configuration stored locally for inspection
- Clear error messages with actionable guidance

**Self-Contained**
- Single binary with no external dependencies
- Infrastructure-as-Code templates embedded in the binary
- Resources resolved on demand and cached per user

**Safety**
- Explicit commands for destructive operations
- State preserved for troubleshooting
- No silent failures or data loss

**Expandability**
- Presets that combine in any number and order, such as a cloud preset
  followed by an installation preset
- Preset scripts that define a preset's lifecycle in code
- Extensible configuration system
- Template-based customization

### User Experience Goals

- Get from installation to running database in under 5 minutes
- No need to install Terraform, cloud CLIs, or other tools
- Works on any major development platform (Linux, Mac, Windows)
- Obvious next steps at each stage
- Easy to clean up when done

## Requirements and Constraints

### Platform Support
- **Deployment platforms:** Users can run the launcher on Linux, macOS, or Windows
- **Deployment targets:** Cloud presets and the local preset
- **Distribution:** Single statically-compiled binary per platform

### Prerequisites
- **Infrastructure credentials:** Cloud presets require provider credentials via environment variables (e.g., `AWS_PROFILE`)
- **Network access:** Required for cloud API calls and software downloads
- **Disk space:** Sufficient for deployment directory (~500MB)

### Design Constraints
- No external tool dependencies at runtime
- No interactive credential prompts (automation-friendly)
- State stored locally (deployment directory)
- One deployment per directory
- Deployment directory must be preserved until destruction

## Application Workflow

### Sidecar lifecycle

One shared service manages sidecar definitions, reconciliation, and reported
outcomes. A deployment backend applies a desired set and reports what it
observes; a deployment whose backend does not run sidecars reports them as
unsupported. Local runtimes own container networking and whatever publication
their platform requires. Deploy, start, stop, and destroy converge the saved
definitions. Sidecar failures remain separate from database lifecycle
outcomes. See the
[sidecar guide](../user-docs/content/sidecars.md) for configuration and
user-visible behavior.

### Initialization Flow

The `init` command prepares a deployment directory:

1. Create deployment directory structure
2. Copy the selected presets and their dependencies, and record their order
3. Persist the variable values and workflow state
4. Run each preset's `init` function, which generates files from the values

**Output:** A self-contained deployment directory ready for provisioning.

### Deployment Flow

The `deploy` command provisions infrastructure and installs the database:

1. **Prepare** - Run every preset's `prepare` function, which checks host
   prerequisites before the operation is recorded as in progress
2. **Merge files** - Merge every preset's `files/` directory into the
   deployment, with later presets taking precedence
3. **Deploy** - Run every preset's `deploy` function, which provisions
   resources and publishes node details
4. **Install** - Run every preset's `install` function, which installs the
   database and reports progress
5. **Display instructions** - Show user how to connect

**Output:** Running Exasol database with connection information.

The launcher owns the workflow state, locking and interrupt handling. Preset
scripts run inside these operations and use launcher primitives for local
commands, node commands, OpenTofu and the local runtime. An unattended
installation style (node-local orchestration, launcher monitors only) is
recommended, but not enforced.

### Connection Flow

The `connect` command provides database access:

1. Read connection details from deployment directory
2. Establish SQL connection to database
3. Launch interactive SQL shell

### Destruction Flow

The `destroy` command tears down all resources:

1. Read deployment state
2. Run every preset's `destroy` function in reverse preset order, so a later
   preset can still reach the nodes an earlier preset created
3. Clean up state files (optional)

## Local Runtime Architecture

Local deployments share one Podman installation policy that owns database images, containers, persistent data, and script language containers.

On Linux and Windows, the policy executes directly against host Podman through one shared host runtime. Each platform contributes its own prerequisites, its start-time re-checks, and the environment installation commands run through, so the container lifecycle carries no platform branching. On macOS, a runtime starts a managed VM, establishes labeled service forwarding, stages artifacts through a shared directory, and executes the same policy inside the VM. Effective host endpoints are returned to the deployment workflow after the runtime starts.

The Exasol Local runner that manages that VM is a separate component from the Exasol Launcher. It owns only the VM lifecycle, forwarding, shared directory, and guest command execution, and does not own application containers or expose its command transport through deployment state.

A runtime that needs to change the host declares the change and the exact commands it intends to run; the command layer decides whether to apply them. This keeps approval policy and terminal detection out of the runtimes, and lets a runtime request a change without knowing how it will be presented. Preparation runs before the workflow records an operation in progress, so a declined or failed prerequisite leaves the deployment retryable.

On Windows the containers run inside Podman's default machine, which the launcher borrows rather than owns: it creates the machine if absent and starts it if stopped, but never changes an existing machine's configuration, and leaves it running when a deployment is destroyed. The deployment's database files are not part of that machine — they live in the deployment directory on the host filesystem and are mounted in, which on Windows means they cross the machine's filesystem passthrough.

## Cloud Infrastructure Architecture

### Infrastructure-as-Code Approach

**Why OpenTofu?**
- Declarative infrastructure definition
- Idempotent operations (safe to re-run)
- State management for tracking resources
- Provider ecosystem for cloud APIs
- Open-source alternative to Terraform

### General Infrastructure Principles

**Compute:**
- Virtual machines (EC2 instances on AWS)
- Single-node or multi-node cluster support
- Configurable instance types
- Fixed node naming scheme for consistency

**Storage:**
- Separate volumes for OS and database data
- Configurable volume sizes and types
- Data volumes encrypted

**Networking:**
- Public IP addresses for external access
- Fixed internal IP scheme for cluster communication
- Network isolation between deployments
- Firewall rules for security

**Security:**
- SSH key-based access (generated per deployment)
- Secrets stored locally with restricted permissions
- Cloud credentials from environment (never stored)

### Preset Interfaces

The launcher interacts with every preset through one model: a manifest that
declares variables, dependencies and default presets, and an optional script
whose lifecycle functions call launcher primitives. Built-in presets use the
same model as external presets. For the manifest, lifecycle functions,
primitives and conventions, see [Preset Development](presets.md).

**Configuration (Input):**
- Variable values declared by each preset's manifest and persisted in launcher
  state
- Files each preset contributes, merged into the deployment before deploy

**Execution:**
- Starlark scripts evaluated by the launcher, one lifecycle function at a time
  across all presets
- OpenTofu invoked as a subprocess by presets that use it, with its state
  managed locally

**Outputs (Consumed by the launcher):**
- Node details and node access published by presets
- Secrets required by the launcher
- Named commands, such as the container shell

**Installation:**
- Implemented by an installation preset, such as `ubuntu`
- May be unattended (node-local orchestration) or launcher-driven
- Should provide clear progress and actionable failures for end users

### Cloud Preset Details

Each cloud preset documents in its README:
- Resource specifications (compute, storage, networking)
- Security configurations
- Variable definitions
- Deployment lifecycle
- Network topology

## State and Configuration Management

### Deployment directory compatibility

Because the deployment directory is long-lived while the launcher evolves over time, the launcher validates that a deployment directory is compatible with the current launcher version before executing any command that operates on that directory.

For the compatibility contract and user-facing behavior, see [Deployment directory compatibility](deployment_compatibility.md).

### Deployment Directory

The deployment directory is the central artifact containing everything needed to manage a deployment:

**State:**
- Launcher state: the ordered presets, their variable values and the workflow
  state (used to detect interrupted or failed operations)

**Presets:**
- One copy of every preset and dependency, so later commands run the code that
  the deployment was created with
- Files merged from every preset

**Outputs:**
- `deployment.json` - Deployment information (IPs, connection details)
- `secrets.json` - Credentials required by the launcher (sensitive)
- SSH private key referenced by cloud deployment node metadata

### Resource Cache

Launcher-managed resources are resolved on demand and stored in a per-user cache so they can be reused across deployments. Cache metadata records source information, validation data, size, and last-use timestamps; cleanup uses the launcher cache retention configuration, with a built-in default when no user configuration exists.

The build resolves the launcher resource specification for its target platform and
embeds only the referenced blobs. A `glob` resource expands during generation
into independently resolvable `<group>/<member>` resources. Presets may carry a
resource specification of their own; it forms a temporary layer over launcher
resources while that preset's functions run.

Users can inspect and maintain the cache with `exasol cache list`, `exasol cache clean`, `exasol cache clean --invalid`, `exasol cache clean --incomplete`, `exasol cache clean --all`, `exasol cache unlock`, and `exasol diag cache`. Diagnostics are read-only and include cache, lock, metadata, and checksum state.

**Key characteristics:**
- Self-contained (portable to another machine if needed)
- Contains sensitive data (should be excluded from version control likely)
- Store state required for updates and destruction (be careful to keep it)
- Can be inspected and modified by advanced users

### Secrets Management

**Generation:**
- SSH keys generated during cloud infrastructure provisioning
- Database passwords generated randomly
- Secrets written with restrictive file permissions (0600)

**Storage:**
- All secrets stored in deployment directory
- No secrets stored in the launcher itself
- Cloud credentials read from environment variables

**Usage:**
- SSH keys used for remote execution in cloud deployments
- Database passwords used for connection and passed to installer

## Error Handling and Observability

### Error Handling Strategy

- **Fail fast:** Stop immediately on errors with clear messages
- **Context preservation:** Include relevant context in error messages
- **State preservation:** Maintain state even after failures for troubleshooting
- **Actionable guidance:** Suggest next steps when possible

### Logging

- **Pretty logs (TTY):** Human-readable output when running interactively
- **JSON logs (non-TTY):** Machine-readable for automation/CI
- **Verbosity control:** Configurable log levels via flags
- **No persistent logs:** Output to stdout/stderr only (user can redirect if needed)

## Extensibility

### Adding Presets

A new deployment target or installation approach is a new preset. Built-in
presets are picked up by the build without changes to launcher code, and
external presets work the same way from a path, a Git repository or an
archive:

1. **Write the manifest** - Declare variables, dependencies and default presets
2. **Write the script** - Define lifecycle functions, or load a shared library
   such as the OpenTofu lifecycle
3. **Document the preset** - Create a preset README
4. **Test the deployment lifecycle** - Ensure init, deploy, stop, start and
   destroy work correctly

For the developer-facing requirements, see [Preset Development](presets.md).

### Configuration Extension

New deployment parameters need no launcher code changes: a preset declares a
variable in its manifest, and the launcher exposes it as a flag and passes its
value to the preset's script.

### Customization Points

Users and developers can customize:
- The preset copies in the deployment directory (after `init`, before
  `deploy`)
- Post-deployment scripts (in deployment directory)
- Configuration values (via config file or CLI flags)

## Security Considerations

### Threat Model

**Assets:**
- Cloud credentials (read from environment)
- SSH private keys (in deployment directory)
- Database credentials (in deployment directory)
- Deployment state (in deployment directory)

**Protection mechanisms:**
- Cloud credentials never stored or logged
- Deployment directory has restricted permissions
- Secrets files have 0600 permissions
- State files kept local (user's responsibility to secure)

### Network Security

- Firewall rules limit exposed services
- SSH key-based authentication only (no passwords)
- Configurable allowed CIDR ranges for access control
- Encrypted connections (SSH, TLS) for data in transit

### Best Practices

- Don't commit deployment directories to version control
- Restrict `allowed_cidr` in production deployments
- Destroy deployments when not in use
- Secure the machine running the launcher
