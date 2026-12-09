# preset-composition Specification

## Purpose
Lets a deployment combine one or more presets and their dependencies in a
chosen order, with defined rules for naming, variables, shared files and
compatibility.

## Requirements

### Requirement: A deployment SHALL run its presets in the order given
A deployment SHALL use one or more presets. The launcher SHALL run each
lifecycle step for every preset in the order the presets were given, and run
`stop` and `destroy` in reverse order.

#### Scenario: Deploy follows the given order
- **WHEN** a user runs `exasol install a b c`
- **THEN** the `deploy` functions of `a`, `b` and `c` run in that order

#### Scenario: Destroy runs in reverse order
- **WHEN** a user destroys a deployment initialized with presets `a`, `b` and
  `c`
- **THEN** the `destroy` functions of `c`, `b` and `a` run in that order

#### Scenario: Each step completes for every preset before the next step
- **WHEN** a user deploys with presets `a` and `b`
- **THEN** the `deploy` functions of both presets run before either `install`
  function

### Requirement: A preset selected alone SHALL run with its default presets
A preset SHALL be able to declare default presets. When a user selects one
preset, the launcher SHALL run it followed by its default presets. When a user
selects more than one preset, the launcher SHALL run only the selected presets.

#### Scenario: Default presets complete a single preset
- **WHEN** preset `a` declares default preset `b`
- **AND** a user runs `exasol install a`
- **THEN** the `deploy` functions of `a` and `b` run in that order

#### Scenario: Selected presets replace the defaults
- **WHEN** preset `a` declares default preset `b`
- **AND** a user runs `exasol install a c`
- **THEN** the `deploy` functions of `a` and `c` run in that order
- **AND** no function of `b` runs

### Requirement: A preset's name SHALL come from its location
The launcher SHALL name a built-in preset by its built-in name, a local preset
by the last segment of its path, and a git or archive preset by the last
segment of its subpath or else by its repository or archive name without
`.git`, the archive extension or a ref. A dependency SHALL be named by its
resource name. Two presets with the same name SHALL fail initialization.

#### Scenario: Git preset with a subpath
- **WHEN** a user selects `https://host/presets.git@v1#infra/aws`
- **THEN** the preset is named `aws`

#### Scenario: Duplicate names fail
- **WHEN** a user selects two presets that have the same name
- **THEN** `exasol init` fails
- **AND** the error names the duplicate name

### Requirement: Later commands SHALL use the presets recorded at initialization
The launcher SHALL copy every preset and dependency into the deployment
directory when it is initialized. Later commands on the deployment SHALL run
the copied presets in the recorded order.

#### Scenario: Changed source does not affect a deployment
- **WHEN** a deployment was initialized from a preset location
- **AND** the content at that location changes
- **THEN** `exasol destroy` runs the preset content copied at initialization

### Requirement: Presets SHALL declare dependencies on resource directories
A preset SHALL be able to declare dependencies by resource name. Each
dependency SHALL resolve through the declaring preset's resources, falling back
to the launcher's. A dependency SHALL run before the preset that declares it.
A dependency declared more than once SHALL run once, at its first position. A
dependency's manifest and script SHALL be optional, and a dependency with a
script SHALL have its lifecycle functions run like a preset's.

#### Scenario: Dependency runs before its dependent
- **WHEN** preset `b` declares dependency `a`
- **AND** a user deploys with preset `b`
- **THEN** the `deploy` function of `a` runs before the `deploy` function of
  `b`

#### Scenario: Shared dependency runs once
- **WHEN** presets `b` and `c` both declare dependency `a`
- **AND** a user deploys with presets `b` and `c`
- **THEN** the `deploy` function of `a` runs once, before that of `b`

#### Scenario: Content-only dependency
- **WHEN** a preset declares a dependency that contains neither a manifest nor
  a script
- **THEN** the dependency is copied into the deployment directory
- **AND** no lifecycle function runs for it

#### Scenario: Dependency cycle fails
- **WHEN** preset `a` declares dependency `b` and `b` declares dependency `a`
- **THEN** `exasol init` fails
- **AND** the error names the presets in the cycle

#### Scenario: Dependency that is not a directory fails
- **WHEN** a preset declares a dependency whose resource resolves to a single
  file
- **THEN** `exasol init` fails
- **AND** the error names the dependency

### Requirement: Preset files SHALL merge into the deployment in preset order
The launcher SHALL merge each preset's `files/` directory into the
deployment's `files/` directory before every deploy, in preset order. A file
from a later preset SHALL replace a file from an earlier preset at the same
path. Files a preset writes into its own `files/` directory during `init`
SHALL be part of the merge.

#### Scenario: Later preset replaces a file
- **WHEN** presets `a` and `b` both ship `files/root/etc/motd`
- **AND** a user deploys with presets `a` and `b`
- **THEN** the deployment's `files/root/etc/motd` has the content from `b`

#### Scenario: Generated file is merged
- **WHEN** a preset's `init` function writes a file into its own `files/`
  directory
- **THEN** the file is in the deployment's `files/` directory when `deploy`
  functions run

#### Scenario: Reconfigured value reaches the merged files
- **WHEN** a user changes a variable that a preset writes into its `files/`
  directory
- **AND** then deploys
- **THEN** the deployment's `files/` directory contains the new value

### Requirement: Colliding variable flags SHALL be namespaced by preset name
A variable declared by one preset SHALL be exposed as a flag named after the
variable. When more than one preset declares a variable with the same name,
each of those flags SHALL be prefixed with the preset's name and a dot.

#### Scenario: Unique variable keeps its plain flag
- **WHEN** only preset `aws` declares variable `cluster_size`
- **THEN** the flag is `--cluster-size`

#### Scenario: Colliding variables are prefixed
- **WHEN** presets `aws` and `monitoring` both declare variable `version`
- **THEN** the flags are `--aws.version` and `--monitoring.version`
- **AND** each preset's script receives the value of its own flag

### Requirement: Compatibility SHALL be checked across all presets
A preset's compatibility requirements SHALL be satisfied by what the other
presets of the deployment provide.

#### Scenario: Unmet requirement fails
- **WHEN** a preset requires a capability that no other selected preset or
  dependency provides
- **THEN** `exasol init` fails
- **AND** the error names the preset and the unmet requirement
