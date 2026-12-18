# Design: BucketFS command

## Context

Local deployments expose the database's `/exa` directory on the host at
`<deployment>/local/runtime/exa`, and `bucketfs/<service>/<bucket>` below it is the bucket as the
database sees it under `/buckets/<service>/<bucket>`. The local runtime does not publish the
BucketFS HTTP service. Cloud deployments publish BucketFS on port 2581 to `allowed_cidr`, and new
deployments from the built-in AWS, Azure, Exoscale, and STACKIT presets store read and write
credentials for `bfsdefault/default` in `secrets.json`.

## Goals and non-goals

Goals: one command surface for the common file operations that behaves the same on both deployment
types, safe defaults, and output that tells the user the in-database path of what they uploaded.

Non-goals: creating buckets or services on cloud deployments, changing bucket credentials or
access policy, recursive directory transfer, reporting file sizes, and synchronizing changes made
outside the launcher back to `secrets.json`.

## Observed BucketFS behavior

Verified on a local deployment (macOS, Podman) and a single-node AWS deployment (Exasol 2026.1.2).

| Behavior | Local | Cloud |
| --- | --- | --- |
| Uploaded `.tar.gz` and `.zip` | Stored as is; UDFs see the archive | Stored as is over HTTP; UDFs see `<name>/` with the extracted content and not the archive |
| Deleting an archive | Not applicable | Removes the extracted directory UDFs see |
| New file visible to UDFs | Immediately in an existing bucket; a bucket created while the database runs appears within about 10 seconds | After replication, within seconds |
| Upload to an unknown bucket | Directory becomes a bucket immediately | HTTP 400 |
| Default bucket directory | Absent on macOS until first write, so the first upload creates a new bucket | Always present |
| Listing | Host directory tree | Flat list of file names in the bucket; subdirectory URLs return 404 |
| File size | Host file size | Not reported: HEAD returns `Content-Length: 0`, GET is chunked |
| System files in `default` | None | `EXASolution-<version>/...` UDF plugin files |
| Missing file on download or delete | Filesystem error | HTTP 404 |
| Wrong credential for upload or delete | Not applicable | HTTP 403 |
| Read without credentials | Not applicable | Listing and download succeed; the default bucket is public-read |
| `..` in a request path | Escapes the bucket | Normalized by the server into the bucket root |
| Certificate on port 2581 | Not applicable | Same as port 8563 and matches the stored fingerprint; subject alternative names are URIs only |

## Decisions

### D1. One command group, two backends

`exasol files` resolves the deployment like other commands and picks a backend from the
deployment type: a filesystem backend for local deployments and an HTTPS backend for cloud
deployments. Each backend implements list, put, get, and delete for bucket-relative paths. The
command layer owns argument parsing, path validation, system-file filtering, and output, so both
backends behave the same from the user's point of view.

Alternative considered: publishing the BucketFS HTTP port on local deployments and using HTTPS
everywhere. Rejected because it adds a port, credentials, and runtime changes to the local
deployment for something the host filesystem already provides.

### D2. Bucket-relative paths with a bucket selector

Arguments are paths inside a bucket, such as `vs/adapter.jar`. `--bucket <service>/<bucket>`
selects the bucket, defaulting to `bfsdefault/default`, the bucket both deployment types have.
Absolute paths, `..` segments, and empty segments are rejected before any I/O, because neither
backend rejects them safely. Upload without a target path uses the local file's base name.

Users often copy paths from SQL, so a path starting with `/buckets/<service>/<bucket>/` is accepted
and treated as that bucket and path, and must not contradict an explicit `--bucket`.

### D3. Cloud requests pin the deployment certificate

The HTTPS backend verifies the BucketFS endpoint's certificate against the fingerprint of the
node certificate stored in `deployment.json`, the same check the launcher applies to database
connections. Hostname verification is not possible because the certificate names no DNS or IP
address. Requests go to the stored connection host, which is the node's DNS name, on port 2581.
Reads use the bucket's `read` credential and writes and deletes use the `write` credential from
`secrets.json`; reads send credentials even though the default bucket is public-read, so a private
bucket works the same way.

### D4. Bucket availability and deployment state

On cloud deployments, a bucket with no entry in `secrets.json` fails before any request, naming the
bucket and explaining that only launcher-managed credentials are used. A stopped cloud deployment
fails asking the user to start it.

On local deployments, any `<service>/<bucket>` is accepted and missing bucket directories, including
the default one, are created on upload. The bucket is a host directory, so the command also works
while the local database is stopped; the database sees the files when it starts.

### D5. Uploads report readiness honestly

After a successful upload the command prints the in-database path. Cloud BucketFS replicates files
to nodes asynchronously, and a local bucket created while the database runs appears with a delay, so
success means the file is stored. The command does not wait for visibility; the documentation states
that a file can take a few seconds to become visible to UDFs.

### D6. Output follows the CLI output contract

`ls` prints one path per line in text mode and an array of `{"path": ...}` objects in `--json`
mode. Sizes are omitted on both backends because cloud BucketFS cannot report them without
downloading each file. `upload`, `download`, and `rm` print a single confirmation line. Credentials
never appear in output or launcher logs.

### D7. The local backend unpacks archives like cloud BucketFS

Uploading a `.tar.gz`, `.tgz`, `.tar`, or `.zip` file to a local bucket stores the archive and
extracts it into `<name>/` next to it, where `<name>` is the file name without the archive
extension, replacing an earlier extraction. Deleting the archive removes its tracked extracted
files and preserves files uploaded separately. Local `ls`
lists the archive and every file in its extracted directory. Cloud `ls` uses the listing returned by
the BucketFS service. UDF paths such as `/buckets/bfsdefault/default/<name>/<member>` work on both
deployment types.

Extraction is staged before the command replaces the archive and its directory. The launcher holds
an exclusive deployment lock for file operations and retains the old archive and directory until
both changes succeed. Replacement of an existing local directory requires confirmation or
`--auto-approve`. Entries that would land outside the extraction directory, links, and device
files fail the upload before it stores the archive.

The local bucket additionally exposes the archive file to UDFs, which cloud BucketFS hides. This
difference is harmless and not worth a second storage layout.

Alternative considered: storing archives as is everywhere and documenting the difference. Rejected
because UDF and adapter code written against one deployment type would break on the other.

### D8. System files are hidden

Cloud buckets contain `EXASolution-<version>/` files that the database installs. `ls` hides them by
default and shows them with `--all`, and `rm` and `upload` refuse paths below them.

### D9. Transfers stream and replace

Uploads stream the source file on both backends, so memory use is independent of file size; the
local backend writes to a temporary file in the bucket and renames it into place. Downloads write to
a temporary file next to the target and rename it on success, so a failed download leaves no partial
file. Uploads and downloads replace existing files without prompting, like BucketFS, `cp`, and
`curl -o`.

## Risks

- The default cloud bucket is readable without credentials from any address in `allowed_cidr`. The
  command does not change this, but the documentation must not suggest that the read credential
  protects bucket contents.
- Under rootful Docker, files below `local/runtime/exa` other than the staging directories belong to
  root. Writes to a new bucket directory must still succeed, or fail with a clear message.
- An existing local extraction directory can contain individually uploaded files. Approval covers
  replacing the entire directory, including those files.
