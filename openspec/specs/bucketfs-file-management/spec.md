# bucketfs-file-management Specification

## Purpose
Manage BucketFS files through the launcher on local and cloud deployments.

## Requirements
### Requirement: Upload a file to BucketFS

`exasol files upload <local-file> [<path>]` SHALL store the local file in the selected bucket at
`<path>`, or at the file's base name when `<path>` is omitted, replacing an existing file at that
path, and SHALL print the path under which SQL and UDFs address the file.

#### Scenario: Upload to the default bucket on a local deployment

- **WHEN** a user runs `exasol files upload ./adapter.jar vs/adapter.jar` against a local deployment
- **THEN** the command succeeds and prints `/buckets/bfsdefault/default/vs/adapter.jar`
- **AND** a UDF can read the file at that path within 60 seconds once the database is running

#### Scenario: Upload to the default bucket on a cloud deployment

- **WHEN** a user runs `exasol files upload ./adapter.jar` against a cloud deployment whose `secrets.json` holds credentials for `bfsdefault/default`
- **THEN** the command succeeds and prints `/buckets/bfsdefault/default/adapter.jar`
- **AND** downloading `adapter.jar` from the bucket returns identical content

#### Scenario: Replace an existing file

- **WHEN** a user uploads a file to a path that already holds a file
- **THEN** the command succeeds without prompting and a later download returns the new content

#### Scenario: Upload a missing local file

- **WHEN** the local file does not exist or is a directory
- **THEN** the command fails naming the file, and the bucket is unchanged

### Requirement: Uploaded archives are extracted for UDFs

The system SHALL make each member of a `.tar.gz`, `.tgz`, `.tar`, or `.zip` file uploaded as
`<dir>/<name>.<extension>` readable by UDFs at `/buckets/<service>/<bucket>/<dir>/<name>/<member>`
on both local and cloud deployments, and SHALL remove those members when the archive is deleted.

#### Scenario: Archive members are readable on a local deployment

- **WHEN** a user uploads `lib.tar.gz` containing `inner/a.txt` to a local deployment
- **THEN** a UDF can read `/buckets/bfsdefault/default/lib/inner/a.txt` within 60 seconds
- **AND** `exasol files ls` lists both `lib.tar.gz` and `lib/inner/a.txt`

#### Scenario: Archive members are readable on a cloud deployment

- **WHEN** a user uploads `lib.zip` containing `inner/a.txt` to a cloud deployment
- **THEN** a UDF can read `/buckets/bfsdefault/default/lib/inner/a.txt` within 60 seconds

#### Scenario: Re-uploading an archive replaces its members

- **WHEN** a user approves uploading `lib.tar.gz` again with `inner/a.txt` removed and
  `inner/b.txt` added
- **THEN** UDFs can read `lib/inner/b.txt` and can no longer read `lib/inner/a.txt`

#### Scenario: Deleting an archive removes its members

- **WHEN** a user removes `lib.tar.gz` after separately uploading `lib/note.txt`
- **THEN** the archive and its extracted members are removed
- **AND** UDFs can still read `/buckets/bfsdefault/default/lib/note.txt`

#### Scenario: An existing local extraction has no recorded ownership

- **WHEN** a user removes a local archive whose extracted files have no recorded ownership
- **THEN** the archive is removed and the extracted directory remains available

#### Scenario: Unsafe archive on a local deployment

- **WHEN** a user uploads to a local deployment an archive with a member path containing `..`, an absolute member path, a link, or a device file
- **THEN** the command fails naming the archive, and the bucket is unchanged

### Requirement: Approve replacing existing local archive directories

When a local archive upload would replace an existing directory, the command
SHALL identify the full BucketFS directory path and require explicit approval before changing either
the archive or the directory. Explicit approval is an affirmative answer at a terminal or the
`--auto-approve` flag.

#### Scenario: An interactive user declines replacement

- **WHEN** a user declines the prompt to replace an existing extracted directory
- **THEN** the original archive and directory remain available

#### Scenario: An unattended archive replacement needs approval

- **WHEN** a non-interactive upload would replace an existing directory without
  `--auto-approve`
- **THEN** the command exits with an error naming the directory and shows the retry command with
  `--auto-approve` and the original bucket and deployment selectors
- **AND** the original archive and directory remain available

### Requirement: List files in BucketFS

`exasol files ls [<path>]` SHALL list the files in the selected bucket whose bucket-relative path
equals `<path>` or lies below it, or all files when `<path>` is omitted, excluding files below
`EXASolution-<version>/` unless `--all` is given. With `--json` it SHALL print an array of objects
with each file's bucket-relative `path`.

#### Scenario: List after upload

- **WHEN** a user uploads `vs/adapter.jar` and then runs `exasol files ls vs`
- **THEN** the output contains `vs/adapter.jar`

#### Scenario: List an extracted directory on a local deployment

- **WHEN** a local bucket contains `lib/inner/a.txt` extracted from `lib.tar.gz` and a user
  uploads `lib/note.txt` separately
- **THEN** `exasol files ls lib` lists both `lib/inner/a.txt` and `lib/note.txt`
- **AND** `exasol files ls lib/note.txt` lists `lib/note.txt`

#### Scenario: JSON listing

- **WHEN** a user runs `exasol files ls --json`
- **THEN** stdout contains only a JSON array whose entries have a `path` field

#### Scenario: System files are hidden by default

- **WHEN** a user runs `exasol files ls` on a cloud deployment whose default bucket contains `EXASolution-2026/` files
- **THEN** the output contains none of those files
- **WHEN** the user runs `exasol files ls --all`
- **THEN** the output contains them

#### Scenario: Empty bucket

- **WHEN** a user lists a bucket or prefix with no files
- **THEN** the command succeeds with no lines in text mode and `[]` with `--json`

### Requirement: Download a file from BucketFS

`exasol files download <path> [<local-file>]` SHALL write the file at `<path>` in the selected
bucket to `<local-file>`, or to its base name in the current directory when `<local-file>` is
omitted, replacing an existing local file only when the download completes.

#### Scenario: Round trip

- **WHEN** a user uploads a file and downloads it again on a local or cloud deployment
- **THEN** the downloaded file has the same content as the uploaded file

#### Scenario: Download a missing file

- **WHEN** `<path>` does not exist in the bucket
- **THEN** the command fails naming the path, and no local file is created or changed

### Requirement: Delete a file from BucketFS

`exasol files rm <path>` SHALL delete the file at `<path>` from the selected bucket. `rm` and
`upload` SHALL refuse paths below `EXASolution-<version>/`.

#### Scenario: Delete an uploaded file

- **WHEN** a user deletes a previously uploaded file
- **THEN** the command succeeds and `exasol files ls` no longer lists the file

#### Scenario: Delete a missing file

- **WHEN** `<path>` does not exist in the bucket
- **THEN** the command fails naming the path

#### Scenario: Delete a system file

- **WHEN** a user runs `exasol files rm EXASolution-2026/nschroot` or uploads a file to that path
- **THEN** the command fails explaining that the database manages that path, and the bucket is unchanged

### Requirement: Bucket and path selection

`exasol files` SHALL select a bucket by `--bucket <service>/<bucket>` or by the full database path.
The default is `bfsdefault/default`. File paths may be bucket-relative or use
`/buckets/<service>/<bucket>/<path>`. The command SHALL reject empty and `..` path segments and a
full path that conflicts with `--bucket` before reading or writing files. Local file operations
SHALL stay within the selected bucket when resolving a symbolic link.

#### Scenario: In-database path selects its bucket

- **WHEN** a user runs `exasol files download /buckets/bfsdefault/default/vs/adapter.jar`
- **THEN** the command downloads `vs/adapter.jar` from `bfsdefault/default`

#### Scenario: Path traversal is rejected

- **WHEN** a user runs `exasol files upload ./x.jar ../x.jar`
- **THEN** the command fails explaining that the path must stay inside the bucket, and nothing is written

#### Scenario: Another bucket on a local deployment

- **WHEN** a user runs `exasol files upload ./x.jar --bucket bfsdefault/libs` against a local deployment
- **THEN** the command succeeds and prints `/buckets/bfsdefault/libs/x.jar`

### Requirement: Cloud BucketFS access uses stored credentials and a verified connection

On cloud deployments the command SHALL authenticate with the selected bucket's credentials from
`secrets.json`, using the `read` credential for listing and downloads and the `write` credential for
uploads and deletions, and SHALL accept the BucketFS endpoint only when its certificate matches the
deployment's recorded certificate.

#### Scenario: Bucket without stored credentials

- **WHEN** a user runs any `exasol files` subcommand on a cloud deployment whose `secrets.json` has no credentials for the selected bucket
- **THEN** the command fails before contacting the deployment, naming the bucket and explaining that only credentials stored by the launcher are used

#### Scenario: Unexpected certificate

- **WHEN** the BucketFS endpoint presents a certificate that does not match the deployment's recorded certificate
- **THEN** the command fails reporting a certificate mismatch, and no file is transferred

#### Scenario: Credentials stay out of output

- **WHEN** any `exasol files` subcommand runs on a cloud deployment with verbose logging
- **THEN** terminal output and launcher logs name the service and bucket but contain no credential values

### Requirement: Deployment state is checked before access

The command SHALL require a deployed deployment, SHALL work on a local deployment whether or not
its database is running, and SHALL fail on a stopped cloud deployment asking the user to start it.

#### Scenario: Deployment not yet deployed

- **WHEN** a user runs `exasol files ls` in a deployment directory that is initialized but not deployed
- **THEN** the command fails asking the user to run `exasol deploy` first

#### Scenario: Stopped local deployment

- **WHEN** a user uploads a file to a stopped local deployment and then starts it
- **THEN** the upload succeeds and a UDF can read the file within 60 seconds after the start

#### Scenario: Stopped cloud deployment

- **WHEN** a user runs `exasol files ls` against a stopped cloud deployment
- **THEN** the command fails asking the user to run `exasol start` first

### Requirement: Short command alias

The system SHALL accept `exasol fs` wherever `exasol files` is accepted, with the same
subcommands, flags, and results.

#### Scenario: User uploads through the alias

- **WHEN** a user runs `exasol fs upload <local-file>`
- **THEN** the file is uploaded and its in-database path is printed as with `exasol files upload <local-file>`
