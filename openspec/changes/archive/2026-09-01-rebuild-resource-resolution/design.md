# Design

## Guiding rule

Resolve every decision at the earliest point it can be resolved, and let each
later stage read a concrete answer rather than re-derive it.

## Two specifications, one schema

The authoring specification and the resolved specification share a schema. The
resolved one is the authoring one minus the 2 build directives, `embed` and
`glob`. A hand-written specification and a generated one are read by the same
parser, and a preset author writes exactly what a non-embedded launcher resource
looks like.

```
  resources.yaml (authoring)
        |
        |  resourceembedder, run from the repository root, per GOOS/GOARCH
        |    expands glob patterns into per-member resources
        |    fetches, hashes, and stages blobs under their real extensions
        |    eliminates embed and glob
        v
  data/<goos>_<goarch>/resolved.yaml  +  data/<goos>_<goarch>/blobs/...
        |
        |  hand-written, build-tagged wrapper reads them
        v
     runtime
```

The generator emits data only, never Go. `SKIP_EMBED` is a generator decision:

| authoring        | SKIP_EMBED | resolved URL     |
| ---------------- | ---------- | ---------------- |
| `embed: false`   | either     | upstream         |
| `embed: true`    | set        | upstream         |
| `embed: true`    | unset      | `embedded://...` |
| `embed: always`  | either     | `embedded://...` |

## How embedded data reaches the runtime

The resolved specification carries each blob's hash as its `sha256`, and the
resolver receives an `fs.FS` over the blob directory. This keeps the resolver
free of package-level state, so its tests run in parallel, and needs no
blank import for side effects.

`//go:embed` takes a compile-time literal path, so each supported platform has a
small hand-written, build-tagged wrapper that embeds `all:data/<goos>_<goarch>`.
`all:` makes the tracked `.gitignore` in each platform directory count as a
match, which keeps the package compiling before anything is generated. A
platform with no wrapper falls back to empty defaults, so it still builds, and a
missing generation step is a runtime failure.

Because the whole directory is embedded, generation clears the blob directory
before it writes, so a previous run's blobs never ship.

`internal/resource` never imports the embedded package. `cmd/exasol` and the test
helpers pass the FS in. The generator constructs a resolver with no blobs, so its
embedded source cannot satisfy a fetch, and generation always fetches
independently of the previous build.

## Locator, Descriptor, and field ownership

```go
type Locator struct {
    URL string // the location, with any "@ref" and "#subpath" suffix removed
    Ref string // tag, branch, commit
}

type Descriptor struct {
    Locator Locator
    Sha256  string
    Extract bool
    Subpath string
}
```

Every field has one consumer: the `Locator` goes to the `Source`, `Sha256` to the
cache for verification on store, `Extract` selects an extractor, and `Subpath` is
applied after materialization. The scheme is derived from the URL, because
sources hand the URL to their own libraries intact and an SCP-style git URL has
no scheme.

A specification declares `url`, `ref`, and `subpath` as named fields. The
`url@ref#subpath` grammar is a command-line shorthand parsed by `ParseURI`. Both
forms produce a `Descriptor`. `subpath` is a literal path selected from resolved
content whenever that content is a directory.

## Identity, verification, and integrity

| concern      | owner  | question                                | used for    |
| ------------ | ------ | --------------------------------------- | ----------- |
| identity     | source | is upstream still the same thing?       | cache key   |
| verification | cache  | are these the bytes that were declared? | on store    |
| integrity    | cache  | did my copy change since I wrote it?    | diagnostics |

Verification and integrity are one content hash at 2 times, implemented once in
the cache. Identity is `"sha256:" + Sha256` when declared, and `Probe` otherwise:

| source           | identity                                  |
| ---------------- | ----------------------------------------- |
| embedded blob    | `sha256` of the blob, generator-written   |
| pinned http      | declared `sha256`                         |
| unpinned http    | strong entity tag scoped to the URL, or none |
| git              | resolved commit                           |
| container image  | registry manifest digest                  |
| local directory  | none; `Probe.Local` is set instead        |
| local archive    | path, size, and modification time         |

A transported image archive keeps the metadata the host writes, since the
registry digest supplies its identity. The container source writes the OCI
archive and appends the `manifest.json` that Docker's classic image store
requires, so the layers are written once. A checksum on an image is rejected,
and the digest in the reference pins it. A checksum is optional for every other
artifact, and the generator warns about each artifact whose declaration does not
fix its content.

The generator's `tarGzDirectory` normalizes timestamps, ownership, and
permission bits, because a generated directory blob's hash is its identity on
every build machine.

## Probe

```go
type Probe struct {
    Identity string // empty: the resource is re-fetched on every request
    Local    string // set: Fetch is never called and no copy is stored
}

type Source interface {
    Handles(loc Locator) bool
    Probe(ctx context.Context, loc Locator) (Probe, error)
    Fetch(ctx context.Context, loc Locator, dst string) error
}
```

`Probe` states what a source knows before transferring. `Fetch` places content
at `dst` and returns no path.

```
  Local set, no extract  ->  return Local plus subpath. No index entry.
  Local set, extract     ->  extract from Local into the cache. Index the unpack.
  Local empty            ->  fetch, verify, maybe extract, index.
```

Errors from `Probe` propagate. Weak entity tags are ignored, because they promise
semantic equivalence rather than byte equality, so a strong one can cause a
spurious re-fetch but never stale content. A full 40-character `ref` is returned
without a network call. A floating ref costs one `ls-remote` per resolution.

## Cache layout and staging

```
  <root>/artifacts/<identity-digest>/artifact.tar.gz
  <root>/artifacts/<identity-digest>/unpack/
  <root>/staging/<temp>/
```

The digest is `hash(identity)` alone, since `Extract` and `Subpath` are
presentation: one clone serves every subpath of it, and one download serves an
extracted and an unextracted view. Without an identity, the key falls back to
the locator.

The index record holds identity, the resources sharing the entry, the declared
checksum, the artifact's filename, and retention metadata. The resolver
recomputes paths from the descriptor, and a cache hit is confirmed against the
filesystem, so deleting part of the cache causes a refetch.

Every fetch and every extraction stages into `staging/<temp>/` and is renamed
into place, so the existence of `artifacts/<digest>/` means the entry is
complete. `unpack/` is staged and renamed on its own, since it may be added to
an entry that already holds the artifact.

The cache schema version is bumped. An index from an earlier launcher is
deleted at startup, or by the first operation that takes the cache lock, since
a cache holds only content that can be fetched again. Diagnostics stay
read-only. An index from a later launcher is refused with both remedies:
upgrade, or `cache clean --all`.

## Glob is build-time expansion

`glob` is pattern-valued and expands at build time into one resource per match,
named `group/member`, each with its own blob and cache entry:

```yaml
infrastructure-presets:
  embed: always
  glob: "*"
  artifact:
    any: { url: assets/infrastructure }
```

Resolving and listing members both read the specification, and `List` is a
prefix scan. A glob cannot apply in a preset layer, since it is build-time only.

## Preset resource layering

`Layer` derives a resolver that shares the cache. Lookups walk the chain, base
last, so a preset may override launcher resources. The layer is discarded when
the preset's evaluation ends. Every command on a deployment rebuilds the
infrastructure layer from the deployment's stored preset, so its backend and
local runtime resolve what its deploy resolved.

Preset locations are resolved through the base resolver before either layer
applies. The infrastructure and installation layers are siblings derived from
the base, so neither preset sees the other's resources. The layered resolver
travels in the context, so everything running during an evaluation sees it.

`embed` and `glob` in a layer are ignored with a warning naming the directive
and the preset.

Relative locations resolve against the directory of the specification that
declared them: the repository root for the built-in specification, and the
preset's own directory for a preset. Command-line arguments are made absolute
when parsed. The generator rejects a relative local location that would survive
into the resolved specification, because a built binary has no repository root.

## Platform

Platform is applied per lookup, so a preset declaring artifacts for 3 platforms
still loads on a fourth and fails only if that resource is requested. The
platform is the host's, except during cross-compilation, where the generator
supplies the target.

## Resolver

The resolver is the only component that knows the pipeline order. It holds the
specification chain, the source and extractor registries, and the cache, and owns
no transport, unpacking, or storage. It is a concrete struct, since tests fake
artifacts behind `Source`, not the resolver. The registries live on the resolver
rather than in package variables, which gives per-test isolation.

## Preset argument resolution

Names are matched before locations:

| argument    | result                          |
| ----------- | ------------------------------- |
| `aws`       | a known name                    |
| `./aws`     | not a name, so a location       |
| `git://x`   | not a name, so a location       |
| `awsx`      | neither; lists available names  |

A directory named `aws` in the working directory cannot shadow the `aws` preset,
because a plain name never reaches location resolution. The syntactic check of
the argument selects the error message only.
