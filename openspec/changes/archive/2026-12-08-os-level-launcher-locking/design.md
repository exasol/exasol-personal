## Context

The directory mutex implements shared and exclusive locks with marker files inside the locked directory: `.dirmutex.exclusive`, or `.dirmutex.shared.<n>`, renamed as readers come and go. Deployment operations wrap themselves in shared or exclusive locks, and the runtime artifact cache and startup migration use the mutex directly. Interactive commands such as `exasol shell` and `exasol connect` hold a shared lock for their whole session.

The launcher runs on Linux, macOS, and Windows; unit tests run only on Linux in CI. On Linux, deployments live below the home directory, which can be on NFS. Launchers of older versions may still run during the upgrade, and startup migration runs before Cobra parses flags.

## Goals / Non-Goals

**Goals:** no lock outlives its holder; taking a lock is atomic and follows a directory through a rename; one package owns all lock mechanics and messages, commands opt in declaratively, and deployment operations contain no locking; in-use, older-version, and unsupported-filesystem errors tell the user what to do; locking can be disabled per invocation.

**Non-Goals:** locking across machines; excluding older launcher versions, which only know marker files; changing which commands read or change a deployment; waiting with progress output instead of failing fast.

## Decisions

1. **Operating system file locks on a lock file.**

   A file lock primitive wraps non-blocking shared and exclusive locks: `flock` on Linux and macOS, `LockFileEx` on Windows. Callers poll at a short retry interval, so lock timeouts and context cancellation apply while waiting. Release unlocks before closing, so a child process forked at that moment cannot keep the lock. `fcntl` byte-range locks were rejected because they belong to the process, so two handles in one process would not exclude each other and closing either handle would drop both. Locking the directory itself was rejected because `LockFileEx` takes only files.

2. **Lock files live in a local, launcher-owned folder.**

   A lock file inside the locked directory blocks renaming and deleting it on Windows, races `remove` on Unix, where a waiting launcher can lock a file that no longer has a name, and puts launcher files into directories selected by mistake. Lock files therefore live in a locks folder, chosen from the filesystem of the launcher's durable root so that every launcher of a user on one machine chooses the same one, unless the user selects one:

   - If `EXASOL_LAUNCHER_LOCKS_DIR` is set on Linux or macOS, the folder is the path it names, used only if that path is absolute and names an existing folder of the user on a known local filesystem that other users cannot write to. The launcher does not create it, because a missing folder is more likely a typo than a request. Windows rejects the variable: its launcher folder in `%LOCALAPPDATA%` is always local, and checking folder access there would need the Windows access control API for no use.
   - On a known local filesystem (ext4, XFS, Btrfs, ZFS, tmpfs, overlayfs, F2FS, vfat, exFAT, ntfs3, APFS, HFS+, NTFS, ReFS), the folder is `locks` below the durable root. This covers Windows, where the durable root is in `%LOCALAPPDATA%`, and nearly all Linux and macOS installations.
   - Otherwise on Linux, it is `exasol/launcher/locks` below `/run/user/<uid>`, used only if that directory is owned by the user, not writable by other users, and on tmpfs. WSL creates it with mode `0755`, which still keeps other users from preparing lock files. The path is derived from the user ID, because `XDG_RUNTIME_DIR` is missing or different under `sudo`, `su`, and `cron`. Lock files and holder records there get the sticky bit, which exempts them from the periodic clean-up of the runtime directory.
   - Otherwise, a command that needs a lock fails with the unsupported-filesystem error.

   Locks on a network filesystem were rejected even where the lock call succeeds: on Linux, NFS implements `flock` as a byte-range lock, with the process-wide semantics rejected in decision 1, an NFSv4 client can lose a lock silently when its lease expires, and NFSv3 without a lock service can hang instead of failing. A list of known local filesystems was preferred over a list of network ones, which easily misses Lustre, GPFS, or CephFS; an unknown local filesystem only moves the locks to the runtime directory. `~/.cache` shares the home directory's filesystem. `/tmp` and `/dev/shm` let other users create the folder first, are cleaned by age, and differ for services with a private `/tmp`. Applying `EXASOL_LAUNCHER_LOCKS_DIR` only where no other folder is usable was rejected: a user sets it deliberately and expects it to apply, at the cost that launchers started with and without it do not exclude each other.

   A lock file is named after the locked directory's identity: device and inode on Unix, volume serial number and file index on Windows, both of which survive a rename. A directory that is not on a known local filesystem is named after its resolved path instead, because filesystems such as `sshfs` generate inode numbers that can change; since a rename changes that name, the startup migration also holds the lock of a directory's new path while it moves the directory. After locking, the holder checks that the lock file's path still refers to the opened file and that the directory still exists, and for identity names that the path still refers to a directory with that identity; it retries if the lock file or the directory was replaced and reports a directory that is gone as missing. A holder that releases the exclusive lock of a directory that no longer exists removes the lock file. The check of the lock file makes this safe for launchers already waiting on the removed file, also when a new directory reuses the inode.

3. **Holder records feed in-use errors.**

   After acquiring, a holder writes a record next to the lock file with its command path, such as `exasol shell`, its process ID, and its start time, and removes it on release. Arguments are not recorded, so secrets on the command line never reach disk. In-use errors list the records whose processes still run; records of ended processes are ignored and pruned. Records never take part in the locking decision, so a reused process ID can at worst produce a misleading name. Writing the holder into the lock file was rejected because it does not work for several shared holders, and an exclusive lock on Windows keeps other processes from reading the file.

4. **Commands declare their access, and the command layer locks.**

   A command declares shared access, exclusive access, or no deployment lock as an annotation, like the existing initialized-deployment requirement. The root pre-run hook takes the declared lock once, after deployment resolution and compatibility checks and before the deployment log session starts, and `Execute` releases it when the command returns, before the post-command version check. `init` and `install` declare that the directory may be created first. A test walks the command tree and requires every runnable command to declare its access. `exasol start` and `exasol stop` declare that an in-use deployment skips them with a warning and exit status 0, so scripts that call them while another command runs keep their outcome. Places that are not one command on one deployment use a scoped helper: `exasol info`, the per-entry status in `deployments list`, and `exasol status`, which all report in-use as `operation_in_progress`, the version check, the startup migration, and the runtime artifact cache. In-use errors caused by an older-version lock name the unlock command with the deployment option the user gave. Keeping locks inside operations was rejected because it scatters the policy, nests locks in one process, and lets `install` drop its lock between steps.

5. **One locker per process.**

   A locker has two implementations: operating system locks and a disabled locker that never waits and never locks. `Execute` selects one and attaches it to the context, as it does for the runtime artifact resource manager. Because startup migration runs before Cobra parses flags, `Execute` reads `--no-lock` from the raw arguments with the options of the selected command, together with `EXASOL_LAUNCHER_NO_LOCK`; Cobra registers the same flag for help and validation. Preset options are registered only after the migration, so an option unknown at that point directly before `--no-lock` might take it as its value: the migration then keeps locking, and `Execute` decides again for the command once every option is registered. Requiring `--no-lock` before the subcommand was rejected because it breaks `exasol status --no-lock`. The disabled locker prints its warning once per process.

6. **The locking package classifies errors.**

   Acquisition outcomes map to typed errors with complete user messages: in use, with holders; held by an older version, with the marker path and unlock command; no local folder with lock support (`ENOLCK`, `EOPNOTSUPP`, `ENOTSUP`, Windows `ERROR_NOT_SUPPORTED`, or no folder found by decision 2), with the path, `EXASOL_LAUNCHER_LOCKS_DIR`, `--no-lock`, and a link to the troubleshooting section; an unusable `EXASOL_LAUNCHER_LOCKS_DIR`, with the folder and the reason, or on Windows that the variable is not supported, which the unsupported-filesystem error there does not offer; and directory missing. Transient Windows errors keep their retry. Commands render these errors and never build lock messages.

7. **Older-version markers are read, never written.**

   Existing `.dirmutex.*` markers count as held by an older launcher version. `exasol diag unlock` and `exasol cache unlock` take the exclusive lock without waiting: if a launcher of this version holds it, they fail with the in-use error; otherwise they remove the markers and report whether they removed one. Writing markers as well was rejected because it brings back stale locks and Windows rename failures, so running older and newer launchers at the same time is documented as unsupported.

8. **Interrupts rely on process exit.**

   No signal handler releases locks. On Ctrl-C the launcher interrupts its child processes, waits for them, and exits, and the operating system releases the locks. The deployment stays locked while OpenTofu still writes its state.

## Risks

- [`/run/user/<uid>` is removed when the user's last session ends, so a launcher that outlives it, for example in `tmux`, loses its lock without noticing] → Applies only to network home directories; the network filesystem documentation names it.
- [Launchers of different users, including the same user with and without `sudo`, use different locks folders and do not exclude each other on any filesystem] → The documentation states that a deployment is used by one user at a time, and on a network filesystem by one user on one machine at a time; sharing a deployment directory between users also breaks its file ownership.
- [Lock files accumulate for directories deleted without a release, such as by hand] → Each is one empty file, and holder records are pruned.
- [Windows code paths have no Windows unit tests in CI] → Only reading the identity and the filesystem type and calling `LockFileEx` are Windows-specific; the rest runs on Linux with injected identity and filesystem functions, and the Windows launcher tests in CI cover the integration.
- [Older and newer launchers do not exclude each other] → The changelog's breaking-change note, the upgrade guide, and the unlock help say not to run them at the same time.

## Migration Plan

No data migration. Existing markers block commands until cleared with the unlock commands. Rolling back is safe: an older launcher ignores the new lock files, which hold no state.
