## 1. Bucket paths and local backend

- [x] 1.1 Add bucket path parsing (`--bucket`, bucket-relative and `/buckets/...` forms, traversal rejection, system-file detection) with unit tests.
- [x] 1.2 Add the filesystem backend for local deployments (streaming list, put, get, delete with temporary-file renames, creation of missing bucket directories) with unit tests.

## 2. CLI command group

- [x] 2.1 Add `exasol files ls|upload|download|rm` on the local backend, with deployment resolution, deployment-state checks, `--all`, `--json` for `ls`, launcher tests marked with `openspec("bucketfs-file-management")`, a local live round-trip test including a stopped deployment, and the regenerated CLI reference.

## 3. Local archive extraction

- [x] 3.1 Extract `.tar.gz`, `.tgz`, `.tar`, and `.zip` uploads into `<name>/` in the local backend, replace earlier extractions, remove them with the archive, reject unsafe members, and list files inside extracted directories, with unit tests and a local live test reading a member from a UDF.

## 4. Cloud backend

- [x] 4.1 Add the HTTPS backend using the stored connection host, `secrets.json` credentials, and the stored node certificate fingerprint, with unit tests against a local TLS server, launcher tests for missing credentials and stopped deployments, and cloud live tests for upload, list, download, delete, and archive members.

## 5. Documentation

- [x] 5.1 Update BucketFS sections in `user-docs/` to use the command, state that the default cloud bucket is public-read, and add a `CHANGELOG.md` entry under `Added` with an example invocation.
