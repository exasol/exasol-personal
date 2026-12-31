## Why

Getting a file into BucketFS takes different manual steps on local and cloud deployments. Local
users must find the deployment directory and copy into `local/runtime/exa/bucketfs`. Cloud users
must extract the node address and write password from `deployment.json` and `secrets.json` with
`jq`, then call `curl --insecure` against port 2581. Both are needed for everyday work such as
staging UDF resources, virtual schema adapters, and JDBC drivers, and the cloud steps bypass the
certificate pinning that the launcher already applies to database connections.

## What Changes

- Add an `exasol files` command group, with the short alias `exasol fs`, that works the same way on local and cloud deployments:
  - `exasol files ls [<path>]` lists files below a bucket path.
  - `exasol files upload <local-file> [<path>]` uploads a file and prints the path that SQL and
    UDFs use (`/buckets/<service>/<bucket>/<path>`).
  - `exasol files download <path> [<local-file>]` downloads a file.
  - `exasol files rm <path>` deletes a file.
- Paths are relative to a bucket. `--bucket <service>/<bucket>` selects the bucket and defaults to
  `bfsdefault/default`.
- On local deployments the command reads and writes the deployment's BucketFS directory on the
  host. On cloud deployments it uses the BucketFS HTTPS service and the credentials stored in
  `secrets.json`, and verifies the deployment's certificate.
- Uploaded archives are addressable by UDFs as extracted directories on both deployment types; the
  local backend unpacks them the way cloud BucketFS does. Replacing an existing local extraction
  directory requires approval. Removing an archive preserves separately uploaded files.
- `ls` hides database-managed system files unless `--all` is given and supports `--json`. All
  subcommands accept the usual deployment selectors, and local deployments work while stopped.
- User documentation for BucketFS uses the command for both deployment types and keeps the manual
  `curl` and filesystem steps as background.

## Capabilities

### New Capabilities

- `bucketfs-file-management`: list, upload, download, and delete BucketFS files on local and cloud
  deployments through the launcher.

### Modified Capabilities

- `bucketfs-credentials`: the documentation requirement now points both local and cloud users to
  the `exasol files` command.

## Impact

- New CLI command group and a BucketFS client with a filesystem backend for local deployments and
  an HTTPS backend for cloud deployments.
- Cloud deployments created before BucketFS credentials were stored in `secrets.json` cannot use
  the command; it reports how to proceed instead.
- User docs (`connect.md`, `local-deployment.md`, `limitations.md`, `virtual-schemas.md`, `udfs.md`),
  CLI reference, and `CHANGELOG.md`.
