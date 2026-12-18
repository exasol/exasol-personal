# Launcher locking

## Overview

The locking package, `internal/locking`, coordinates launcher processes that use the same directory, such as a deployment directory or the resource cache. It takes shared or exclusive operating system file locks on a lock file outside the locked directory. The operating system releases a lock when its holder exits, also after a crash or kill, so no lock outlives its process.

A `Locker` is selected once per process and attached to the context; `With` runs a function while holding a lock. The operating system locker locks; the disabled locker never waits and never locks.

## Locks folder

Lock files live in a launcher-owned folder, chosen so that every launcher of a user on one machine chooses the same one:

- if `EXASOL_LAUNCHER_LOCKS_DIR` is set on Linux or macOS: the folder it names, only if the path is absolute and names an existing folder that is owned by the user, not writable by other users, and on a known local file system; the launcher never creates it, and an unusable value fails with `LocksDirError`, as does any value on Windows
- if the launcher folder, `~/.exasol/launcher` or `%LOCALAPPDATA%\exasol\launcher` on Windows, is on a known local file system (ext4, XFS, Btrfs, ZFS, tmpfs, overlayfs, F2FS, vfat, exFAT, ntfs3, APFS, HFS+, NTFS or ReFS on a local drive): `locks` below it
- otherwise on Linux: `exasol/launcher/locks` below `/run/user/<uid>`, only if that directory is owned by the user, not writable by other users, and on tmpfs; the user ID comes from the process, not from `XDG_RUNTIME_DIR`, which is missing under `cron` and still names the original user's directory under `sudo`, and files there get the sticky bit, which exempts them from periodic clean-up of the runtime directory
- otherwise: no folder, and locking fails with `NoLockSupportError`

While the launcher folder does not exist yet, its nearest existing parent decides.

## Lock file names

A directory on a known local file system has a lock file named `id-<identity>.lock`, where the identity is device and inode on Unix and volume serial number and file index on Windows; both survive a rename, so the lock follows a renamed directory. Any other directory has a lock file named `path-<hash>.lock` after its resolved path, compared without case on Windows, because such file systems can change inode numbers; renaming it changes its lock file.

## Acquiring

Acquiring opens the lock file, creating it if needed, and tries a non-blocking lock. While another process holds a conflicting lock, it retries every 200 ms until the context ends or, without a deadline, for one second. The `OnWait` option is called once when acquiring starts to wait, so a caller can tell the user. The `NoWait` option fails at once instead, for a caller that skips a directory in use.

After locking, the holder checks that the lock file path still refers to the opened file, that the directory still exists, and, for identity names, that the directory still has that identity. If the lock file or the directory was replaced, it retries; if the directory is gone, it reports `MissingDirectoryError`. These checks keep a waiter that opened a lock file before it was removed from holding a lock that excludes nobody, also when a new directory reuses the inode.

On Windows, acquiring and releasing also retry when a file operation fails because another process briefly holds a conflicting handle (sharing, access, or lock violation). If that error persists until the deadline, acquiring returns it instead of an in-use error, because the lock may never have been held.

## Moving a locked directory

A lock file named after the directory's identity follows a rename. A path-named lock file does not, so a holder that renames the directory passes the `MovingTo` option with the new path, which need not exist yet: for a path-named lock, acquiring then also locks the lock file named after the new path, with the symbolic links of its existing prefix resolved. Releasing removes that lock file again if the directory did not move there.

## Inspecting

`Inspect` reports without waiting whether a launcher of this version holds a directory, with its running holders, and the marker of an older launcher version, if any. It takes the exclusive lock for a moment to find out, without a holder record, so a launcher acquiring at that moment retries once.

## Releasing

Release unlocks before it closes the lock file, so a child process forked at that moment cannot keep the lock. A holder that releases an exclusive lock of a directory that no longer exists removes the lock file, if its path still refers to the held file. Other lock files stay in place; each is an empty file.

## Holder records

After acquiring, a holder writes a record next to the lock file, named `<lock file name without .lock>.<pid>-<random>.holder`, with its command, process ID, and process start time, and removes it on release. Records are published with a rename, so readers never see a partial record. An in-use error lists the records whose processes still run with the recorded start time; records of ended processes, and invalid records, are removed whenever records are read, including after each acquisition. Records never take part in the locking decision.

## Older launcher versions

Older launcher versions lock with marker files in the locked directory: `.dirmutex.exclusive` or `.dirmutex.shared.<n>`. This package never creates them. A directory with a marker counts as locked by an older version: acquiring keeps retrying and then reports `OlderVersionError` with the marker path and the unlock command given with the `UnlockCommand` option.

`ClearOlderVersionLocks` takes the exclusive lock without waiting and ignores markers while doing so. If a launcher of this version holds the lock, it fails with `InUseError`; otherwise it removes all markers and reports whether it removed one. The disabled locker removes and reports markers without locking.

## Errors

Every error carries a complete user message:

- `InUseError`: the path and the running holders, with the advice to wait for them or stop them
- `OlderVersionError`: the path, the marker path, and the unlock command
- `NoLockSupportError`: the path, why no local folder with file lock support was found or that the file system refused the lock, `EXASOL_LAUNCHER_LOCKS_DIR` except on Windows, `--no-lock` and `EXASOL_LAUNCHER_NO_LOCK` as the workaround when no other launcher command uses the path, and a link to the troubleshooting section
- `LocksDirError`: the value of `EXASOL_LAUNCHER_LOCKS_DIR` and why it is unusable, or on Windows that it is not supported
- `MissingDirectoryError`: the path; it matches `fs.ErrNotExist`
