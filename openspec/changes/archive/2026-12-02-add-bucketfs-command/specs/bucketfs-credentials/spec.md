## MODIFIED Requirements

### Requirement: Documentation explains the deployment-specific BucketFS workflow

The system SHALL document BucketFS file access through `exasol filesystem` for both local and cloud
deployments, SHALL describe for cloud deployments where the default bucket's credentials and HTTPS
endpoint are stored for use outside the launcher, and SHALL state that the default cloud bucket's
contents are readable without credentials from addresses permitted by `allowed_cidr`.

#### Scenario: Cloud user uploads a file

- **WHEN** a cloud deployment user follows the BucketFS instructions
- **THEN** the instructions show how to upload a file with `exasol filesystem upload`, how to find the stored credentials and HTTPS endpoint for other clients, and link to Exasol's documentation for additional buckets and database access

#### Scenario: Cloud user evaluates bucket confidentiality

- **WHEN** a cloud deployment user reads the BucketFS instructions
- **THEN** the instructions state that files in the default bucket can be listed and downloaded without credentials from any permitted address, and that the write credential is required to change them

#### Scenario: Local user uploads a file

- **WHEN** a local deployment user follows the BucketFS instructions
- **THEN** the instructions show how to upload a file with `exasol filesystem upload` and where the bucket's files are kept in the deployment directory
