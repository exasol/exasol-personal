# node-access Specification

## Purpose
Lets presets publish deployment node details and how to reach each node, so
connection information, shells and commands on nodes work the same for every
preset.

## Requirements

### Requirement: Presets SHALL publish node details
A preset script SHALL be able to add or update a node's details. The launcher
SHALL validate the details, and published details SHALL be visible to later
preset functions and later commands.

#### Scenario: Published node appears in info
- **WHEN** a preset publishes a node with a host and a database port
- **THEN** `exasol info --json` reports that node with its endpoint

#### Scenario: Later preset reads a published node
- **WHEN** an earlier preset publishes a node during `deploy`
- **THEN** a later preset's `deploy` function can read that node's details

#### Scenario: Invalid details fail the operation
- **WHEN** a preset publishes a node with a database port and no host
- **THEN** the operation fails
- **AND** the error names the node and the missing field

### Requirement: Presets SHALL publish node access as a declared kind
A preset SHALL be able to publish how to reach a node as one of these kinds:
`ssh`, with a user, port and key file; or `command`, with an executable given
as a resource or a path, arguments for an interactive session and arguments
placed before a command. An unknown kind SHALL fail the operation.

#### Scenario: Unknown kind fails
- **WHEN** a preset publishes node access with an unknown kind
- **THEN** the operation fails
- **AND** the error names the kind

### Requirement: Host shells SHALL use the published node access
`exasol shell host` SHALL open an interactive session on the selected node
through its published access, and run a given command instead when one is
supplied.

#### Scenario: SSH session without a local SSH client
- **WHEN** a node publishes `ssh` access
- **AND** a user runs `exasol shell host --node n11` on a host without an SSH
  client installed
- **THEN** an interactive session on `n11` opens

#### Scenario: Command access runs a command
- **WHEN** a node publishes `command` access
- **AND** a user runs `exasol shell host -- uname -a`
- **THEN** the launcher runs the executable with the command arguments
  followed by `uname -a`

#### Scenario: Command access resource resolves on use
- **WHEN** a node publishes `command` access with a resource executable
- **AND** the resource cache was cleared after the access was published
- **THEN** `exasol shell host` resolves the resource again and opens the
  session

#### Scenario: Node without access
- **WHEN** a node publishes no access
- **AND** a user runs `exasol shell host` for that node
- **THEN** the command fails
- **AND** the error names the node and states that it has no shell access

### Requirement: Presets SHALL publish named commands for shells
A preset SHALL be able to publish a named command that runs on a given node,
with or without a terminal. `exasol shell container` SHALL run the command
published as `container` through that node's access.

#### Scenario: Container shell runs the published command
- **WHEN** a preset publishes a `container` command for node `n11`
- **AND** a user runs `exasol shell container`
- **THEN** the command runs interactively on `n11`

#### Scenario: Missing container command
- **WHEN** no preset publishes a `container` command
- **AND** a user runs `exasol shell container`
- **THEN** the command fails
- **AND** the error states that the deployment has no container shell

### Requirement: Scripts SHALL run commands on nodes through published access
A preset script SHALL be able to run a command or a preset file on one or more
nodes selected by name or pattern, using each node's published access.

#### Scenario: Command on a local deployment node
- **WHEN** a local deployment node publishes `command` access
- **AND** a preset's `install` function runs a command on that node
- **THEN** the command runs through that access
