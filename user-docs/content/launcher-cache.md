# Runtime cache

The Exasol Launcher downloads tools and other runtime files on demand and reuses them across
deployments. It manages these files automatically; installing, using, and managing a database does
not require manual cache maintenance.

[Launcher files](manage-deployments.md#launcher-files) lists where the cache and
its retention setting live.

## Inspect the cache

When troubleshooting a reported download or integrity problem, inspect the cache without changing
it:

```bash
exasol diag cache
```

List the downloaded runtime artifacts with `exasol cache list`. See the
[CLI reference](cli-reference.md#exasol-cache) for the complete cache command surface.

## Clean a failed download

Preview and remove only artifacts that failed integrity checks:

```bash
exasol cache clean --invalid --dry-run
exasol cache clean --invalid
```

For a download that was interrupted before completion, use:

```bash
exasol cache clean --partial-downloads --dry-run
exasol cache clean --partial-downloads
```

The launcher downloads a removed artifact again when it is next required.

## Cache in use

Launcher commands use the cache one at a time. A command that needs the cache while another
launcher command downloads into it waits up to five minutes, then fails with an error that names
the command using the cache, with its process ID and start time. A launcher command releases the
cache when its process ends, also after a crash or a forced termination.

If the error names a lock file such as `.dirmutex.exclusive` in the cache directory, a launcher of
an earlier release uses the cache or was terminated while using it. Confirm that no launcher of an
earlier release is running, then remove its lock:

```bash
exasol cache unlock
```

The command removes only locks of earlier launcher releases and reports whether it removed one. It
fails while a launcher command of the current release uses the cache, but it cannot detect whether
a launcher of an earlier release is still running.
