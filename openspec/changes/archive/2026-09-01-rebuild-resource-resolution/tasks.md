Process notes (not tasks, apply throughout):

- Each numbered item below is one commit, with a Conventional Commits subject
  line and no body.
- Every commit passes `task all` on its own.
- Every scenario in this change's specs maps to a test, and every test added
  here traces to a scenario or is recognizably supplementary.
- The artifacts in this directory are committed only when the change is
  archived.

## 1. Package rename

- [x] 1.1 Move `internal/runtimeartifacts` to `internal/resource` and its test
  helper package to `internal/resource/resourcetest`, and name the concept
  "resource" in help, messages, documentation, and `openspec` test markers.
- [x] 1.2 Move `assets/resources` to `assets/resourcedata`.

## 2. Locator, Descriptor, and specification fields

- [x] 2.1 Add `Locator`, `Descriptor`, and a single `ParseURI` for the `@ref`
  and `#subpath` command-line grammar, replacing the scattered URL parsing.
  Rename the specification's `resource_path` field to `subpath`, add the `ref`
  field, and define `subpath` as one literal path into any resolved directory.
  (2.2 landed with 2.1, since the `ref` field is unusable until its consumers
  read it.)

## 3. Source contract

- [x] 3.1 Replace the fetch redirect and the optional `Identifier` interface with
  `Handles`/`Probe`/`Fetch`, where `Probe` returns `{Identity, Local}` and probe
  errors propagate.
- [x] 3.2 Split identity from verification. Make a checksum optional for every
  artifact, and have the generator warn about each unpinned artifact.

## 4. Per-source identity

- [x] 4.1 Resolve git identity from the commit before fetching, without a remote
  call for a full SHA. Treat `git+https://` and `git+http://` locations as git
  repositories.
- [x] 4.2 Identify a container image by its registry digest, write the OCI
  archive in place with the Docker manifest appended, and remove the
  deterministic repacking. Store an image under a fixed file name and reject a
  checksum on an image.
- [x] 4.3 Identify a checksumless HTTP archive by its strong entity tag.
- [x] 4.4 Identify a local archive by path, size, and modification time, and
  reject a checksum on a local artifact.

## 5. Cache storage

- [x] 5.1 Flatten cache storage to `artifacts/<hash(identity)>/` and bump the
  cache schema version. Delete an earlier cache at startup or on first use, and
  refuse a later one with both remedies. Report shared entries, relative paths,
  and a `null` undeclared checksum when listing.
- [x] 5.2 Stage every fetch and extraction under `staging/<temp>/` and move the
  finished entry into place in one step.
- [x] 5.3 Rename `--partial-downloads` to `--incomplete` and make it remove
  interrupted materializations. Make a preview on an unreadable index predict
  the real run.

## 6. Generated resolved specification

- [x] 6.1 Generate a resolved specification and blob directory per platform,
  with no build directives, blobs under their real extensions, and unembedded
  relative local locations rejected. Remove the generator's Go output. Clear the
  blob directory before each run, and decode the specification strictly.
- [x] 6.2 Add `assets/resourcedata/embedded` with one build-tagged wrapper per
  platform, an `EmbeddedSource` over the injected `fs.FS`, and `resource.New`
  as the constructor, deleting the registration maps and blank imports. (6.2,
  6.3, 7.1, and 7.2 landed with 6.1, since none of them stands alone.)
- [x] 6.3 Make placeholder-only generation emit upstream sources.
- [x] 6.4 Keep a declared `ref` as a separate field end to end, deriving the
  cache key from the locator.

## 7. Build-time glob expansion

- [x] 7.1 Make `glob` a pattern string expanded at build time into one
  `<group>/<member>` resource per match, and remove runtime glob matching.
- [x] 7.2 List group members by prefix scan over the specification.

## 8. Resolver surface

- [x] 8.1 Rename `Manager` to `Resolver`, collapse its surface to `Resolve`,
  `ResolveDescriptor`, and `List`, and move the source and extractor registries
  onto the resolver, removing the `//nolint:paralleltest` markers they caused.
- [x] 8.2 Select the platform lazily per lookup.

## 9. Preset resource layering

- [x] 9.1 Add `Layer(spec)` and apply a preset's own resource specification while
  that preset is evaluated, with both selected presets resolved through launcher
  resources first.
- [x] 9.2 Let a preset override a launcher resource for its evaluation, and build
  every backend and local runtime of a deployment from its stored infrastructure
  preset layer.
- [x] 9.3 Resolve relative preset locations against the preset's directory,
  keeping their form so a local repository with a `ref` resolves, reject a `ref`
  on other sources, and ignore build directives with a warning.

## 10. Preset system cleanup

- [x] 10.1 Distribute shared deployment assets through the resource system.
- [x] 10.2 Match a preset argument against known names before treating it as a
  location.

## 11. Documentation

- [x] 11.1 Update `README.md`, `doc/`, and `CHANGELOG.md` for the resolved
  specification, group naming, preset layering, the renamed cleanup flag, and
  the cache rebuild.
