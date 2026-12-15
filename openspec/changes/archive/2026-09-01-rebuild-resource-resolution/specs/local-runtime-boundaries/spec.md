## MODIFIED Requirements

### Requirement: Launcher startup state is translated once
The system SHALL translate launcher version-check state, installed SLC state, service ports, initialization parameters, deployment paths, and resource paths into runtime-neutral installation settings through shared policy.

#### Scenario: Installed SLC state is unavailable
- **WHEN** the caller does not know the deployment's SLC state
- **THEN** the installation receives a nil SLC list

#### Scenario: Deployment has no installed SLCs
- **WHEN** the caller authoritatively knows that no SLCs are configured
- **THEN** the installation receives a non-nil empty SLC list

#### Scenario: Installation receives a materialized artifact
- **WHEN** a runtime materializes an image or custom package for installation
- **THEN** installation receives paired host and runtime paths without inferring the mapping
