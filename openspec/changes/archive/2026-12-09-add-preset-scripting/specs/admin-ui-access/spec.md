## RENAMED Requirements

- FROM: `### Requirement: Infrastructure presets declare Admin UI support`
- TO: `### Requirement: Presets declare Admin UI support`

## MODIFIED Requirements

### Requirement: Presets declare Admin UI support
The system SHALL allow presets to declare that they support Administration UI exposure through an `admin-ui` provided capability.

#### Scenario: Preset advertises Admin UI support
- **WHEN** a preset includes `admin-ui` in `compatibility.provides`
- **THEN** the launcher treats that preset as capable of exposing Administration UI access

#### Scenario: Preset omits Admin UI support
- **WHEN** a preset does not include `admin-ui` in `compatibility.provides`
- **THEN** the launcher does not assume that Administration UI access is available for deployments using that preset

### Requirement: Deployment metadata contains resolved Admin UI access
The system SHALL represent Administration UI access as optional resolved connection metadata written by the active backend.

#### Scenario: Backend exposes Admin UI
- **WHEN** a backend creates or refreshes a deployment whose infrastructure exposes Administration UI access
- **THEN** `deployment.json` contains an Admin UI connection object with the URL that users can open for that concrete deployment

#### Scenario: Backend does not expose Admin UI
- **WHEN** a backend creates or refreshes a deployment whose infrastructure does not expose Administration UI access
- **THEN** `deployment.json` omits the Admin UI connection object

#### Scenario: Local backend does not expose Admin UI
- **WHEN** the Exasol Local backend writes deployment metadata
- **THEN** `deployment.json` omits Admin UI connection metadata

#### Scenario: Cloud backend exposes provider-specific Admin UI
- **WHEN** a cloud preset writes deployment metadata for a deployment that supports Admin UI
- **THEN** the Admin UI connection URL uses the provider-specific reachable host or address for that deployment
