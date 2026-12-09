# Presets

The Exasol Launcher uses presets to provision infrastructure and install the
database. A preset is a self-contained directory with a manifest, an optional
script and the files it needs.

A deployment runs one or more presets in the order you give them. A cloud
preset, such as `aws`, provisions the nodes, and an installation preset, such
as `ubuntu`, installs Exasol on them. Stopping and destroying run the presets in
reverse order.

The built-in presets are `aws`, `azure`, `exoscale`, `stackit`, `ionos`,
`local`, and `ubuntu`. A cloud preset selected alone is completed by `ubuntu`,
so these commands are equivalent:

```bash
exasol install aws
exasol install aws ubuntu
```

When you select more than one preset, the launcher runs exactly the presets you
select.

List the built-in presets, and which presets each can be combined with, with:

```bash
exasol presets list
```

`exasol install <preset> --help` describes the selected presets and lists the
parameters each one declares. A parameter keeps its plain flag name, such as
`--cluster-size`, unless two selected presets declare the same name. Then each
of those flags is prefixed with its preset name, such as `--aws.cluster-size`.

## Select a preset source

The `install` command accepts built-in names, filesystem paths, Git
repositories, and archives:

```bash
exasol install <preset>...

exasol install aws
exasol install aws ./my-installation
exasol install ./my-preset
exasol install https://github.com/org/preset.git
exasol install https://github.com/org/preset.git@v1.0
exasol install git+https://github.com/org/preset@v1.0
exasol install https://example.com/preset.tar.gz
exasol install file:///path/to/preset-dir
exasol install file:///path/to/preset.tar.gz
```

A local path starts with `.`, `/`, or `~`, or otherwise contains a path
separator. Local directory URIs are used directly. Local archives are extracted
again when the file changes.

Git sources support HTTPS and SSH URLs. A `git+https://`, `git+http://`,
`git+ssh://`, or `git+file://` URL is a Git repository with or without a `.git`
suffix. Append `@<branch-or-tag>` to select a ref. The launcher resolves the ref
to a commit so that it can reuse the same content on later runs.

Remote `.tar.gz`, `.tgz`, and `.zip` archives can use HTTP or HTTPS. They are
downloaded again on each run unless the server identifies the archive with a
strong `ETag`.

Git repositories and archives accept an optional `#<subpath>` fragment. Use it
to select a preset from a subdirectory in a repository or multi-preset archive:

```bash
exasol install https://github.com/org/presets.git@v1#cloud/aws
```

A deployment keeps its own copy of every preset, so later changes to a preset
source do not affect it.

## Preset scripts

A preset can include a script that defines what it does when you initialize,
deploy, start, stop, or destroy a deployment. A script runs local commands and
commands on the deployment's nodes with your user's permissions and
environment, including your cloud credentials. Use only presets from sources you
trust.
