# Presets

The Exasol Launcher uses presets to provision infrastructure and install the database. A preset is a
self-contained directory of templates and configuration files.

Each deployment combines:

- an infrastructure preset, which provisions a cloud or local environment; and
- an installation preset, which installs and configures Exasol on that environment.

The built-in infrastructure presets are `aws`, `azure`, `exoscale`, `stackit`, `ionos`, and `local`. The
built-in `ubuntu` installation preset is selected by default where applicable.

List the built-in presets with:

```bash
exasol presets list
```

## Select a preset source

The `install` command accepts built-in names, filesystem paths, Git repositories, and archives:

```bash
exasol install <infrastructure-preset> [installation-preset]

exasol install aws
exasol install ./my-preset
exasol install https://github.com/org/preset.git
exasol install https://github.com/org/preset.git@v1.0
exasol install git+https://github.com/org/preset@v1.0
exasol install https://example.com/preset.tar.gz
exasol install file:///path/to/preset-dir
exasol install file:///path/to/preset.tar.gz
```

A local path starts with `.`, `/`, or `~`, or otherwise contains a path separator. Local directory
URIs are used directly. Local archives are extracted again when the file changes.

Git sources support HTTPS and SSH URLs. A `git+https://`, `git+http://`, `git+ssh://`, or
`git+file://` URL is a Git repository with or without a `.git` suffix. Append `@<branch-or-tag>` to
select a ref. The launcher resolves the ref to a commit so that it can reuse the same content on
later runs.

Remote `.tar.gz`, `.tgz`, and `.zip` archives can use HTTP or HTTPS. They are downloaded again on
each run unless the server identifies the archive with a strong `ETag`.

Git repositories and archives accept an optional `#<subpath>` fragment. Use it to select a preset
from a subdirectory in a repository or multi-preset archive:

```bash
exasol install https://github.com/org/presets.git@v1#infra/aws
```
