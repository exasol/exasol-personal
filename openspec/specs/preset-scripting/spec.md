# preset-scripting Specification

## Purpose
Lets a preset define its deployment lifecycle in a script that runs local
commands, uses resources, reads its variables and reports progress, so presets
can support providers and installations the launcher does not implement
itself.

## Requirements

### Requirement: A preset SHALL define lifecycle behavior in an optional script
A preset SHALL be able to ship a script that defines functions for the
`prepare`, `init`, `deploy`, `install`, `start`, `stop` and `destroy` steps.
The launcher SHALL run a preset's function for each step of the operation the
user requested. A step the script does not define SHALL do nothing for that
preset.

#### Scenario: Deploy runs the deploy and install functions
- **WHEN** a user deploys with a preset whose script defines `deploy` and
  `install`
- **THEN** the launcher runs the preset's `deploy` function and then its
  `install` function

#### Scenario: Undefined function does nothing
- **WHEN** a user stops a deployment whose preset script defines no `stop`
  function
- **THEN** the stop operation completes for that preset without running any
  preset behavior

#### Scenario: Preset without a script
- **WHEN** a user installs a deployment with a preset that ships no script
- **THEN** every lifecycle step completes for that preset without running any
  preset behavior

### Requirement: Prepare SHALL run before an operation is recorded
The launcher SHALL run every preset's `prepare` function before a deploy or
start operation is recorded as in progress. A failed or declined `prepare`
SHALL leave the deployment in the state it had before the command.

#### Scenario: Failed prepare leaves the deployment retryable
- **WHEN** a preset's `prepare` function fails during `exasol start`
- **THEN** the command reports the failure
- **AND** `exasol status` reports the same status as before the command

### Requirement: Scripts SHALL read their preset's variables
A script SHALL receive the values of the variables its preset declares: the
value the user supplied, or the declared default.

#### Scenario: Supplied value reaches the script
- **WHEN** a user initializes a deployment with a value for a variable the
  preset declares
- **THEN** the preset's script receives that value

#### Scenario: Default value reaches the script
- **WHEN** a user initializes a deployment without a value for a declared
  variable
- **THEN** the preset's script receives the declared default

### Requirement: Variables SHALL apply only on their declared platforms
A variable that lists host platforms SHALL be exposed as a flag and passed to
the script only on those platforms.

#### Scenario: Variable for another platform
- **WHEN** a preset declares a variable for macOS only
- **AND** a user runs `exasol install <preset> --help` on Linux
- **THEN** the help does not list the variable's flag

### Requirement: Scripts SHALL pass declared variables to OpenTofu
A script SHALL be able to pass its preset's variables to its OpenTofu
configuration without the configuration declaring them again.

#### Scenario: Manifest variable is available in OpenTofu
- **WHEN** a preset declares a variable only in its manifest
- **AND** its script passes its variables to OpenTofu
- **THEN** the preset's OpenTofu configuration can use that variable's value

### Requirement: Scripts SHALL run local commands on every supported host
A script SHALL run local commands given as argument lists, with each argument
passed to the command unchanged, on Linux, macOS and Windows. A script SHALL
run a command through the host's shell only when it asks for a shell.
Commands SHALL inherit the launcher's environment.

#### Scenario: Argument with spaces stays one argument
- **WHEN** a script runs a command with an argument that contains spaces
- **THEN** the command receives that argument as one argument

#### Scenario: Shell command on Windows
- **WHEN** a script runs a command string through the shell on Windows
- **THEN** the command runs through the Windows command interpreter

#### Scenario: Resource executable for the host platform
- **WHEN** a script runs an executable resolved from a resource that declares
  artifacts per platform
- **THEN** the command runs the artifact for the host's operating system and
  architecture

#### Scenario: Provider credentials reach the command
- **WHEN** a user sets a provider credential in the environment
- **AND** a script runs a local command
- **THEN** the command receives that environment variable

### Requirement: Scripts SHALL report command progress through log patterns
A script SHALL be able to attach patterns to a command. Each output line that
matches a pattern SHALL be reported with the pattern's message, in which
capture groups are substituted. A pattern marked as an error SHALL be reported
as an error. The command's exit code alone SHALL decide whether the command
failed.

#### Scenario: Matching line is reported
- **WHEN** a command prints `STEP: Installing` and the script attached a
  pattern `STEP: (.+)` with message `$1`
- **THEN** the launcher reports `Installing`

#### Scenario: Error pattern does not fail the command
- **WHEN** a command prints a line that matches an error pattern
- **AND** the command exits successfully
- **THEN** the launcher reports the message as an error
- **AND** the command succeeds

#### Scenario: Windows line endings
- **WHEN** a command prints lines ending in a carriage return and a line feed
- **THEN** substituted messages contain no carriage return

#### Scenario: Invalid pattern fails when the script loads
- **WHEN** a script declares a pattern that is not a valid regular expression
- **THEN** the operation fails before any preset function runs
- **AND** the error names the invalid pattern

### Requirement: Scripts SHALL load code from the launcher and declared dependencies
A script SHALL be able to load launcher-provided modules and files from the
dependencies its preset declares. Loading from a name that is neither the
launcher nor a declared dependency SHALL fail.

#### Scenario: Script loads a dependency's file
- **WHEN** a preset declares a dependency
- **AND** its script loads a file from that dependency
- **THEN** the script can use the functions that file defines

#### Scenario: Undeclared name fails
- **WHEN** a script loads from a name its preset does not declare as a
  dependency
- **THEN** the operation fails
- **AND** the error names the undeclared dependency

### Requirement: Script failures SHALL fail the operation with a clear error
A failing command, an expired wait or an explicit failure in a script SHALL
fail the operation and report the error message. The launcher SHALL record the
failure in the deployment's state as it does for other failures of that
operation. A script SHALL be able to run a command without failing and read
its exit code and output instead.

#### Scenario: Failing command fails the deployment
- **WHEN** a command run by a preset's `deploy` function exits with a non-zero
  code
- **THEN** `exasol deploy` fails and reports the command's error
- **AND** `exasol status` reports a failed deployment

#### Scenario: Script-defined failure message
- **WHEN** a preset function fails with a message
- **THEN** the command reports that message

#### Scenario: Checked exit code
- **WHEN** a script runs a command that exits with a non-zero code and asks
  not to fail
- **THEN** the script receives the exit code and output
- **AND** the operation continues

#### Scenario: Script location in debug output
- **WHEN** a preset function fails and debug logging is enabled
- **THEN** the log shows the script file and line where the failure occurred

### Requirement: Interrupting an operation SHALL stop the script
Interrupting the launcher during an operation SHALL stop the running script
and its commands, and record the operation as interrupted.

#### Scenario: Interrupted deploy
- **WHEN** a user interrupts `exasol deploy` while a preset function runs a
  local command
- **THEN** the command stops
- **AND** `exasol status` reports the deployment as interrupted
