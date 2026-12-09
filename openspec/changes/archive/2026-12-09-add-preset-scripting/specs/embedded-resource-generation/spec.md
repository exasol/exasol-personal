## MODIFIED Requirements

### Requirement: Built-in preset directories are embedded through generation
Built-in preset directories SHALL be embedded through the build-time resource generator as one independently addressable resource per preset, not through native Go source embedding.

#### Scenario: A new preset directory needs no source-code edit
- **WHEN** a new built-in preset directory is added under the existing preset catalog entry's
  matching location
- **THEN** the build-time generator embeds it without any change to Go source code

#### Scenario: Preset content resolves through the resource cache at runtime
- **WHEN** the launcher reads a built-in preset directory at runtime
- **THEN** it resolves that directory through the resource cache, exactly as any other
  embedded resource

#### Scenario: Reading one preset does not materialize the others
- **WHEN** the launcher reads one built-in preset directory
- **THEN** no other preset directory in the same catalog is materialized
