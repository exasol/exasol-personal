## MODIFIED Requirements

### Requirement: Exasol Personal deploys to IONOS Cloud with token authentication
`exasol install ionos` SHALL provision an Exasol Personal cluster in the IONOS Cloud contract that the API token in `IONOS_TOKEN` belongs to, adding the `ubuntu` preset by default.

#### Scenario: Install a single-node cluster with defaults
- **WHEN** a user with a valid token in `IONOS_TOKEN` runs `exasol install ionos`
- **THEN** a single-node cluster with 4 dedicated cores and 16 GB RAM is provisioned in `de/fra`
- **AND** `exasol connect -c "SELECT 1"` returns a result

#### Scenario: Install a multi-node cluster
- **WHEN** a user runs `exasol install ionos --cluster-size 2`
- **THEN** a two-node cluster is provisioned and each node has its own public IP address

#### Scenario: Install without a valid token
- **WHEN** a user runs `exasol install ionos` without a valid token in `IONOS_TOKEN`
- **THEN** the installation fails with an authentication error
