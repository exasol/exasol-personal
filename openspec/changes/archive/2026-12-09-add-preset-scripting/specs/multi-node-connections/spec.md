## MODIFIED Requirements

### Requirement: Connection selection follows saved deployment support

`exasol connect` SHALL combine the saved login permission with the public node addresses and client-facing database ports reported by the deployment's presets. For deployments permitting logins on all nodes, it SHALL select the exposed eligible endpoints and their shared port. For unmarked deployments, it SHALL use the saved primary connection.

#### Scenario: Multiple eligible cloud nodes

- **WHEN** a user connects to a deployment that records support for connections on all nodes and exposes multiple public database endpoints with the same port
- **THEN** the launcher supplies all eligible node addresses to the database driver

#### Scenario: Only a secondary node is publicly exposed

- **WHEN** a deployment permits logins on all nodes and the presets report a public database endpoint only for a secondary node
- **THEN** the launcher uses that secondary node's public host and database port

#### Scenario: Known nodes have no public endpoints

- **WHEN** a deployment permits logins on all nodes and the presets report nodes without public database endpoints
- **THEN** the connection attempt fails with an error identifying the missing endpoints

#### Scenario: Unmarked deployment

- **WHEN** a user connects to a deployment whose saved presets omit multi-node support
- **THEN** the launcher uses its saved primary host and database port

#### Scenario: Local deployment

- **WHEN** a user connects to a local deployment
- **THEN** the launcher uses its saved local database endpoint

#### Scenario: Driver cannot represent the endpoints

- **WHEN** eligible database endpoints use different ports
- **THEN** the connection attempt fails with an error identifying the shared-port requirement
