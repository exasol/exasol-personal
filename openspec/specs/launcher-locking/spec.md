# launcher-locking Specification

## Purpose
Defines how launcher commands coordinate access to deployments, the runtime artifact cache, and startup migration: who may run at the same time, when access ends, how contention is reported, and how locking is disabled.
## Requirements
### Requirement: Launcher commands SHALL coordinate access to a deployment
A launcher command that changes a deployment SHALL run only while no other launcher command uses that deployment. Commands that only read a deployment SHALL run alongside each other. A command that cannot get access within its waiting time SHALL fail with an in-use error, with these exceptions: `exasol status`, `exasol deployments list`, and `exasol info` SHALL report the deployment as `operation_in_progress`, and `exasol start` and `exasol stop` SHALL leave the deployment unchanged, print the in-use message as a warning on standard error, and exit with status 0.

#### Scenario: Concurrent changing commands exclude each other
- **WHEN** a launcher command that changes a deployment runs
- **AND** another launcher command that changes the same deployment starts
- **THEN** the second command fails with an in-use error without changing the deployment

#### Scenario: Reading commands run alongside each other
- **WHEN** an `exasol shell` session uses a deployment
- **AND** `exasol info` runs on the same deployment
- **THEN** `exasol info` reports the deployment information

#### Scenario: Status during a changing command
- **WHEN** a launcher command that changes a deployment runs
- **AND** `exasol status` or `exasol info` runs on the same deployment
- **THEN** the command reports `operation_in_progress`

#### Scenario: Stop during a changing command
- **WHEN** `exasol deploy` runs on a deployment
- **AND** `exasol stop` runs on the same deployment
- **THEN** `exasol stop` exits with status 0 without changing the deployment
- **AND** standard error contains the in-use message naming `exasol deploy`

### Requirement: Deployment access SHALL end with the launcher process
A deployment or cache that a launcher process used SHALL be available to the next launcher command as soon as that process has ended, including after a crash or forced termination, without an unlock command.

#### Scenario: Forcefully terminated launcher
- **WHEN** a launcher command that changes a deployment is terminated with `SIGKILL`
- **THEN** the next launcher command on that deployment is not reported as in use

#### Scenario: Interrupted launcher
- **WHEN** a user interrupts a launcher command with Ctrl-C
- **THEN** the deployment stays in use until the launcher and the processes it waits for have exited
- **AND** the next launcher command after that is not reported as in use

### Requirement: In-use errors SHALL identify the launcher commands holding access
An in-use error for a deployment or the runtime artifact cache SHALL list each running launcher command that holds it, with its command, process ID, and start time, and SHALL tell the user to wait for those commands to finish or to stop them.

#### Scenario: Deployment used by a shell session
- **WHEN** `exasol shell` with process ID 4711 uses a deployment
- **AND** `exasol deploy` on that deployment fails with an in-use error
- **THEN** the error names `exasol shell`, process ID 4711, and the time the shell started
- **AND** the error tells the user to wait for it to finish or to stop it

### Requirement: Locking SHALL be optional per invocation
The `--no-lock` option and the `EXASOL_LAUNCHER_NO_LOCK` environment variable set to `1` or `true` SHALL run a command without waiting for, honoring, or taking deployment, runtime artifact cache, or startup migration locks. Such a command SHALL print a warning on standard error that names the option or variable and states that concurrent launcher commands can then corrupt deployment state.

#### Scenario: Command runs while another command holds the deployment
- **WHEN** `exasol deploy` uses a deployment
- **AND** `exasol status --no-lock` runs on the same deployment
- **THEN** `exasol status` reports the deployment status without an in-use error
- **AND** standard error contains a warning naming `--no-lock`

#### Scenario: Locking disabled through the environment
- **WHEN** `EXASOL_LAUNCHER_NO_LOCK=1` is set
- **AND** a user runs `exasol info --json`
- **THEN** standard output contains only the JSON result
- **AND** standard error contains a warning naming `EXASOL_LAUNCHER_NO_LOCK`

### Requirement: Locking SHALL work for deployments on network filesystems
Launcher commands of one user on one machine SHALL coordinate access as specified for local deployments when the deployments, the runtime artifact cache, or the user's home directory are on a network filesystem, provided the launcher finds a local folder with file lock support for that user. When it finds none, a command that needs a lock SHALL fail with an error that names the path it could not lock, explains that the launcher needs a local folder with file lock support, describes `EXASOL_LAUNCHER_LOCKS_DIR` for selecting such a folder where it is supported, and describes `--no-lock` and `EXASOL_LAUNCHER_NO_LOCK` for running one launcher command at a time without locks.

#### Scenario: Home directory on NFS in a login session
- **WHEN** the user's home directory is on NFS and the user has a login session on a Linux machine
- **AND** `exasol deploy` runs on a deployment
- **AND** a second `exasol deploy` on the same deployment starts
- **THEN** the second command fails with an in-use error without changing the deployment

#### Scenario: No local folder for locks
- **WHEN** the user's home directory is on NFS and the user has no login session, as in a container
- **AND** a user runs `exasol status`
- **THEN** the command fails with an error naming the path and the missing local lock folder
- **AND** the error describes `EXASOL_LAUNCHER_LOCKS_DIR`, `--no-lock`, and the condition for running without locks

### Requirement: Users SHALL be able to select the folder for launcher locks
On Linux and macOS, when `EXASOL_LAUNCHER_LOCKS_DIR` is set to a non-empty value, launcher commands of that user SHALL keep their locks in the folder it names and SHALL log that folder at INFO level. A command that needs a lock SHALL fail with an error that names the variable, the folder, and the reason when the value is not an absolute path or the folder does not exist, is not a folder, belongs to another user, is writable by other users, or is not on a local filesystem. On Windows, a command that needs a lock SHALL fail with an error stating that the variable is not supported.

#### Scenario: Locks folder on a local disk
- **WHEN** the user's home directory is on NFS and the user has no login session, as in a container
- **AND** `EXASOL_LAUNCHER_LOCKS_DIR` names an existing folder of the user on a local disk
- **AND** `exasol deploy` runs on a deployment
- **AND** a second `exasol deploy` on the same deployment starts
- **THEN** the second command fails with an in-use error without changing the deployment

#### Scenario: Mistyped locks folder
- **WHEN** `EXASOL_LAUNCHER_LOCKS_DIR` names a folder that does not exist
- **AND** a user runs `exasol status`
- **THEN** the command fails with an error naming `EXASOL_LAUNCHER_LOCKS_DIR`, the folder, and that it does not exist
- **AND** the folder still does not exist

#### Scenario: Locks folder on Windows
- **WHEN** `EXASOL_LAUNCHER_LOCKS_DIR` is set on Windows
- **AND** a user runs `exasol status`
- **THEN** the command fails with an error stating that `EXASOL_LAUNCHER_LOCKS_DIR` is not supported on Windows

### Requirement: Selected directories SHALL contain only their own content
Launcher commands SHALL keep coordination files out of deployment directories and any other directory selected with `--deployment-dir`.

#### Scenario: Status on a directory that is not a deployment
- **WHEN** a user runs `exasol status --deployment-dir` on an existing empty directory
- **THEN** the directory is still empty afterwards

#### Scenario: Removed deployment leaves no directory
- **WHEN** a user removes a deployment with `exasol remove`
- **THEN** the deployment directory no longer exists

### Requirement: Locks of older launcher versions SHALL be honored and clearable
A deployment or cache lock that an older launcher version created SHALL make commands of this version report the deployment or cache as in use, with an error that names the lock file and the matching unlock command, including the `--deployment` (`-d`) or `--deployment-dir` option the user selected the deployment with. `exasol diag unlock` SHALL remove such locks of the selected deployment and report whether it removed one. While a running launcher of this version uses the deployment, `exasol diag unlock` SHALL fail with an in-use error. Its help SHALL state that it cannot detect whether an older launcher version is still running.

#### Scenario: Lock left by an older launcher version
- **WHEN** an older launcher version left a lock on the deployment named `dev`
- **AND** a user runs `exasol deploy -d dev`
- **THEN** the command fails with an error naming the lock file and `exasol diag unlock -d dev`

#### Scenario: Clearing an older-version lock
- **WHEN** an older launcher version left a lock on a deployment
- **AND** a user runs `exasol diag unlock`
- **THEN** the command reports that it removed the lock
- **AND** the next command on that deployment is not reported as in use

#### Scenario: Nothing to clear
- **WHEN** no lock of an older launcher version exists on a deployment
- **AND** a user runs `exasol diag unlock`
- **THEN** the command reports that there was no lock to remove

#### Scenario: Unlock while this version uses the deployment
- **WHEN** `exasol shell` of this version uses a deployment
- **AND** a user runs `exasol diag unlock`
- **THEN** the command fails with an in-use error naming `exasol shell`
