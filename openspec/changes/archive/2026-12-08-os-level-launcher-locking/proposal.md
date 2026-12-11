## Why

The launcher locks a deployment, the runtime artifact cache, and the startup migration with marker files inside the locked directory, taken and released inside about 30 deployment operations. A marker outlives a launcher that crashes or is killed, so every later command fails until the user runs an unlock command that its own error warns against. Taking a marker is not atomic, so concurrent commands can leave a deployment that every command, unlock included, reports as invalid (GitHub #515). Scripts, editors, and agents increasingly run several launcher commands at once, and the launcher path migration moves every deployment directory on the first start after an upgrade, often from several commands at the same time.

Related issue: [SPOT-34137](https://exasol.atlassian.net/browse/SPOT-34137).

## What Changes

- Deployment, runtime artifact cache, and startup migration locks are operating system file locks that end with the launcher process, also after a crash or kill.
- Commands declare whether they read or change the selected deployment, and the command layer takes and releases that lock once per command. Deployment operations no longer lock.
- Lock files live in a launcher-owned folder on a local filesystem, so deployment directories and other directories selected with `--deployment-dir` contain only their own content, and users whose home directory is on a network filesystem keep working locks on their machine.
- An in-use error names each running launcher command that holds the deployment or cache, with its process ID and start time, and says to wait for it or stop it.
- The global option `--no-lock` and the environment variable `EXASOL_LAUNCHER_NO_LOCK` run a command without locks, with a warning. When the launcher finds no local folder that supports file locks, the error names the path and explains this workaround.
- `exasol diag unlock` and `exasol cache unlock` clear only locks of older launcher versions, report whether they removed one, and refuse while a running launcher of this version holds the lock.
- A launcher waiting for another launcher's startup migration says so.
- **BREAKING**: launchers of this version and of older versions do not lock each other out.

## Capabilities

### New Capabilities

- `launcher-locking`: coordination of concurrent launcher processes on a deployment, in-use errors, recovery from older-version locks, filesystems without lock support, and running without locks.

### Modified Capabilities

- `runtime-artifact-cache`: cache unlocking clears only older-version locks and reports its result; lock contention names the holders.
- `launcher-path-migration`: concurrent startup migrations wait for each other with a notice and leave no locks behind.

## Impact

The change affects the command layer (root hooks, command annotations, global flags), the deployment operations that took locks, the runtime artifact cache, the startup migration, the unlock commands, and launcher paths. A new locking package and file lock primitive replace the directory mutex, using `golang.org/x/sys`, which is already a dependency. User documentation (troubleshooting, glossary, scripting, cache, network filesystems), the CLI reference, and the changelog change.
