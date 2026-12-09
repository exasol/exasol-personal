## MODIFIED Requirements

### Requirement: A preset SHALL declare its own resource specification
A preset or dependency SHALL be able to ship a resource specification of its
own, using the same format the launcher uses. Resources it declares SHALL be
resolvable while that preset's functions run.

#### Scenario: Preset without a specification is unaffected
- **WHEN** a preset ships no resource specification
- **THEN** the launcher resolves resources exactly as it does for any other
  preset

#### Scenario: Invalid preset specification is ignored with a warning
- **WHEN** a preset ships a resource specification that is not valid
- **THEN** the launcher emits a warning naming the preset
- **AND** the launcher resolves resources as if the preset shipped no
  specification

#### Scenario: Unrecognized field in a preset specification is reported
- **WHEN** a preset's resource specification declares a field the launcher does
  not define
- **THEN** the launcher's warning names that field

### Requirement: Preset selections SHALL resolve from launcher resources
The launcher SHALL resolve every preset selected on the command line from
launcher resources before applying any preset's resource layer.

#### Scenario: Launcher-selected installation preset remains selected
- **WHEN** a selected preset declares a resource matching a preset selected
  after it
- **THEN** the launcher evaluates the later preset as selected from launcher
  resources

#### Scenario: Launcher-selected infrastructure preset remains selected
- **WHEN** a selected preset declares a resource matching a preset selected
  before it
- **THEN** the launcher evaluates the earlier preset as selected from launcher
  resources

### Requirement: Preset resources SHALL be scoped to one evaluation
Resources declared by a preset SHALL apply while that preset's functions run,
for every command that works on its deployment, and while its dependencies are
resolved. Each preset's layer SHALL derive directly from the launcher
resources.

#### Scenario: One preset's resources do not reach another
- **WHEN** two presets each declare a resource under the same name
- **THEN** each preset resolves its own declaration while its functions run

#### Scenario: An infrastructure preset override applies to later commands on its deployment
- **WHEN** a deployment's preset overrides a launcher resource
- **AND** a later command runs that preset's functions
- **THEN** the command resolves the preset's declaration

#### Scenario: Dependency resolves through its dependent's resources
- **WHEN** a preset declares a resource and a dependency of the same name
- **THEN** the launcher resolves the dependency from the preset's declaration
