Each implementation task below maps to exactly one code-only commit that passes
the full check suite. Group 4 is validation and produces no commit.

## 1. Per-sidecar files

- [x] 1.1 Read and write saved definitions as `sidecars/<name>.yaml`, fill
  `container.name` from the file name, ignore hidden files, and return per-file
  errors prefixed with the file's relative path. Make named operations fail with
  a sidecar's file error, report invalid files in status without a name, info,
  and list, keep an invalid sidecar's container during reconciliation
  and record its failure, delete an invalid file on removal, skip invalid files in
  port selection and the MCP suggestion, and report an invalid `mcp.yaml` in the
  MCP lookup. Update the launcher test helpers to write per-sidecar files.
  Verify `task tests-unit`
  covers parsing, file naming, ignored non-`.yaml` files, permissions, and each
  caller's handling of an invalid file, and that the launcher tests cover each
  new or modified scenario of `sidecar-configuration` and `sidecar-lifecycle`
  with one test.

## 2. Migration from sidecars.yaml

- [x] 2.1 Migrate `sidecars.yaml` inside the exclusive deployment lock: write
  each entry as written to its own file, skip names that already have a file,
  and delete `sidecars.yaml` last. Fail reads while an undecodable
  `sidecars.yaml` remains. Verify `task tests-unit` covers a full migration and
  an undecodable `sidecars.yaml`, and that the launcher and live tests cover
  each migration scenario with one test.

## 3. Documentation

- [x] 3.1 Describe per-sidecar files, per-file errors, and the migration in
  the user documentation for custom sidecars, update the contributor sidecar
  format notes, and add a `Breaking Changes` changelog entry under `Unreleased`.
  Verify `task docs-check` passes.

## 4. Validation

- [x] 4.1 Run `task all` and confirm formatting, linting, unit tests and the
  launcher tests pass on the finished branch.
