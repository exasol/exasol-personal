# Connect to the database

Run `exasol info` after installation to display database connection details. The deployment's
`secrets.json` contains the credentials needed by database clients.

See [Connect to Exasol](https://docs.exasol.com/db/latest/connect_exasol.htm) for supported drivers and
client applications.

## Find node endpoints

`exasol info` lists public database endpoints reported by the infrastructure preset. Eligibility
combines that exposure with the login permission recorded in the saved installation preset.
For automation, `exasol info --json` includes `connection.endpoints` with each node's `host`,
`dbPort`, and `eligible` flag. The existing `connection.host` and `connection.dbPort` fields
continue to describe the primary connection.

For a cloud deployment that supports connections on all nodes, use the endpoints marked
`eligible: true` to build a multi-host connection. For example, the [JDBC connection URL](https://docs.exasol.com/db/latest/connect_exasol/drivers/jdbc.htm)
for two nodes is:

```text
jdbc:exa:203.0.113.11,203.0.113.12:8563;fingerprint=<connection.certFingerprint>
```

Use the shared database port from the eligible endpoints, the reported certificate fingerprint,
and credentials from `secrets.json`. Addresses without a public endpoint are omitted. Endpoint information comes from
the saved deployment details. An `eligible: true` endpoint is permitted by that configuration;
it may still be offline or unreachable. `info` does not probe network availability.

For older deployments, other nodes are labeled `topology only` and have `eligible: false`.
Use the primary connection for these deployments. Local deployments have a single connection.

A cloud preset may expose only some nodes. If known nodes have no public database endpoints,
`connection.endpoints` is an empty array and `connect` reports missing eligible endpoints.
The installation’s multi-node permission alone does not provide a public network path.

## Connection selection

For new cloud deployments, `exasol connect` combines the installation preset’s saved login
permission with the public node addresses and database ports reported by the infrastructure
preset. Only that eligible subset is supplied to the Exasol driver. The launcher chooses a host
and tries another if the transport connection fails or stalls;
it verifies the stored cluster certificate fingerprint on every attempted connection. This
handles an unavailable node while opening a session; an established session is not reconnected
automatically after a node fails.

Deployments retain the installation preset copied when they were initialized. Deployments
without recorded multi-node support continue to use the saved primary host, including those
created during the earlier unrestricted-license rollout. Updating the launcher alone does not
change their connection selection. Older launchers retain their primary-host behavior where
the existing deployment-version compatibility rules permit access.

## Use the built-in SQL client

Start an interactive SQL session:

```bash
exasol connect
```

Run one or more semicolon-separated statements without opening an interactive session:

```bash
exasol connect -c "SELECT 1; SELECT 2"
```

Run statements from a file:

```bash
exasol connect -f script.sql
```

`--command` and `--file` are mutually exclusive. Non-interactive execution stops at the first failed
statement and exits with a non-zero status.

## Select the output format

Use `--csv` for CSV output:

```bash
exasol connect --csv -c "SELECT * FROM PRODUCTS" > products.csv
```

Use `--json` for machine-readable output. A non-interactive invocation writes one JSON document for
all statements, including SQL errors. An interactive `exasol connect --json` session writes one JSON
document per statement.

For scripts, including the structured error and process exit-status contract, see
[Scripting the launcher](scripting.md#execute-sql-non-interactively).

## Limit query output

Interactive query output is limited to 100 rows by default. Piped input and `--command` or `--file`
return the full result unless you set a limit.

```bash
exasol connect --max-rows 0
echo "SELECT * FROM PRODUCTS;" | exasol connect --max-rows 1000
```

Use `--max-rows 0` for unlimited interactive output.

For SQL syntax, functions, and data types, see the
[Exasol SQL reference](https://docs.exasol.com/db/latest/sql_reference.htm).

## Access the deployment host

Open an interactive host shell, or pass a command after `--` to run it directly:

```bash
exasol shell host
exasol shell host -- ip route
```

Host shell access is available for cloud deployments and macOS local deployments.

## Use Exasol Admin

Exasol Admin is available for cloud deployments. The installation output and `exasol info` show its
URL. Its credentials are stored in `secrets.json`.

The browser can display a warning because Exasol Admin uses a self-signed certificate. Verify that
you are connecting to your deployment before accepting the certificate warning.

Exasol Admin is not available for local deployments.

## Manage BucketFS files

[BucketFS](glossary.md#bucketfs) holds files that UDFs and adapter scripts read, such as JARs,
models, and libraries. Use `exasol files` or `exasol fs` on local and cloud deployments:

```bash
exasol files upload ./example.jar vs/
exasol files ls
exasol files download vs/example.jar ./copy.jar
exasol files rm vs/example.jar
```

`upload` prints the path SQL and UDFs use, for example
`/buckets/bfsdefault/default/vs/example.jar`. Paths are relative to the bucket selected with
`--bucket`, which defaults to `bfsdefault/default`, and commands also accept the `/buckets/...` form.
An uploaded `.tar.gz`, `.tgz`, `.tar`, or `.zip` archive is extracted for UDFs into a directory
named after the archive without its extension, so members of `vs/lib.tar.gz` appear below
`/buckets/bfsdefault/default/vs/lib/`. Newly uploaded files can take a few seconds to become visible
to UDFs, and a new bucket on a running local deployment can take up to a minute. See the
[CLI reference](cli-reference.md#exasol-files) for all options.

Local deployments keep buckets below `local/runtime/exa/bucketfs/<service>/<bucket>` in the
deployment directory, so `exasol files` also works while the database is stopped and any bucket
name can be used. Cloud deployments must be running and are accessed through the BucketFS HTTPS
service, using the credentials stored in `secrets.json` and the certificate recorded at
installation.

### Archive files on local and cloud deployments

Suppose you upload `lib.zip`, which contains `member.txt`, and then separately upload
`note.txt` to `lib/note.txt`.

| Bucket path | Local `files ls` and `files download` | Cloud `files ls` and `files download` |
| --- | --- | --- |
| `lib.zip` · the uploaded archive | Available | Available |
| `lib/member.txt` · created by extraction | Available | Unavailable |
| `lib/note.txt` · uploaded separately | Available | Available |

A UDF can read both `lib/member.txt` and `lib/note.txt` on either deployment type.

On either deployment type, `exasol files rm lib.zip` removes the archive and its extracted files
and keeps the separately uploaded `lib/note.txt`. If a local archive was extracted without
launcher tracking, removing it leaves its directory in place.

Replacing a local archive replaces its entire extracted directory after confirmation, including
any files uploaded there separately. Use `--auto-approve` in scripts to allow that change, for
example `exasol files upload ./lib.zip --auto-approve`. Choose a different archive path to keep both
directories.

### Use BucketFS on cloud deployments from other clients

New deployments initialized with the current built-in cloud presets store credentials for service
`bfsdefault`, bucket `default`, in `secrets.json`. The optional `bucketfs` object is keyed by service
name; each service's `buckets` object is keyed by bucket name. Each bucket contains `read` and `write`
objects with `username` and `password` fields. Use username `r` for downloads and `w` for uploads
and deletions. Uploads and deletions require the write password.

The default bucket is public-read: from any address permitted by `allowed_cidr`, its files can be
listed and downloaded without credentials. Do not store confidential files in it.

Other clients reach the bucket at `https://<node-address>:2581/default/<path>`:

```bash
DEPLOY_DIR=$(exasol info --json | jq -r '.deploymentDir')
NODE=$(jq -r '.nodes.n11.publicIp' "$DEPLOY_DIR/deployment.json")
BUCKET_USER=$(jq -r '.bucketfs.bfsdefault.buckets.default.write.username' "$DEPLOY_DIR/secrets.json")
curl --fail --insecure --user "$BUCKET_USER" --upload-file ./example.jar \
  "https://$NODE:2581/default/example.jar"
```

This example requires `jq`. Curl prompts for the password: use
`bucketfs.bfsdefault.buckets.default.write.password` from `secrets.json`. The example accepts the
deployment's self-signed certificate with `--insecure`; verify that the address belongs to your
deployment. Pass the same deployment selector to `info` when using a named deployment.

The launcher establishes these credentials during installation and retains them across stop/start.
Older deployment directories retain their extracted presets; a launcher upgrade does not add these
credentials. Changes made outside the launcher, including additional buckets and password changes,
are not synchronized back to `secrets.json`, and `exasol files` uses only the stored credentials.

For additional buckets and access policy, see the
[BucketFS overview](https://docs.exasol.com/db/latest/administration/on-premise/bucketfs/bucketfs_overview.htm).
For SQL connections and grants, see
[Database access to BucketFS](https://docs.exasol.com/db/latest/administration/on-premise/bucketfs/database_access.htm).
