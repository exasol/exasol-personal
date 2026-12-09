## MODIFIED Requirements

### Requirement: Launcher SHALL persist deployment preset identity
The launcher SHALL persist the identity of every selected preset and
dependency, in the order the deployment runs them, when a deployment directory
is initialized. A preset selected by location SHALL be identified by that
location in canonical form.

#### Scenario: Built-in preset identity is persisted
- **WHEN** a user initializes a deployment directory with built-in presets
- **THEN** the launcher state records each selected preset name in the order
  given

#### Scenario: Dependencies are persisted in run order
- **WHEN** a user initializes a deployment directory with a preset that
  declares a dependency
- **THEN** the launcher state records the dependency before the preset

#### Scenario: Preset identity is available for later command decisions
- **WHEN** a user later runs `init`, `config`, or `install` in the initialized deployment directory
- **THEN** the command can compare the requested preset identity with the persisted preset identity
- **AND** the command does not infer same-preset behavior only from current command arguments

#### Scenario: Location identity survives content changes
- **WHEN** a deployment directory is initialized with a preset location
- **AND** the content at that location changes
- **THEN** a later request for the same location has the same preset identity

#### Scenario: Equivalent local locations share one identity
- **WHEN** a user requests the same local preset as a path and as a `file://` URI, or with subpaths that differ only in encoding or a trailing slash
- **THEN** both requests have the same preset identity
