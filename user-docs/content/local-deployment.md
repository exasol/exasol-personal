# Run Exasol locally

Local deployments run on supported macOS, Linux, and Windows computers.

- On macOS, the launcher manages a virtual machine containing Podman and the database. An Apple
  Silicon Mac with at least 8 GB of memory is required.
- On Linux, the database runs directly on the host in Docker or Podman. See
  [Container engine](#container-engine).
- On Windows, the database runs in Docker Desktop with Linux containers, or in Podman's default
  machine. The launcher can install either through Windows Package Manager (`winget`). See
  [Windows host preparation](#windows-host-preparation).

After [installing the launcher](getting-started.md), run:

```bash
exasol install local
```

The launcher starts a single-node Exasol database. Run `exasol info` at any time to display
connection information.

The launcher selects and saves a database port during initialization, preferring `8563`, and keeps
it stable across restarts. To choose one explicitly, run `exasol install local --ports db:9563`.
To change the port later, stop the deployment first, update the configuration, and restart it:

```bash
exasol stop
exasol config set --ports db:9563  # or: exasol config set --ports auto
exasol start
```

If another process claims the saved port while the deployment is stopped, startup reports the
conflict and shows the same explicit and automatic replacement commands.

On macOS, the managed virtual machine uses about half of the detected host memory by default. An
explicitly configured memory value must be at least 4096 MB. Linux and Windows use host-managed
resources, so the virtual-machine sizing options do not apply.

Each new local deployment initializes the `sys` database user with a unique, randomly generated
password and stores it in the deployment's `secrets.json`. `exasol connect` uses it automatically.
Other SQL clients can connect as `sys` with the password from that file. Local deployments created
by earlier launcher versions keep the credential they were created with.

Manage BucketFS files with `exasol filesystem`, as described in
[Connect to the database](connect.md#manage-bucketfs-files). Local deployments keep them in the
deployment directory, so the command also works while the database is stopped. The BucketFS HTTP
service is not available for local deployments.

## Deployment network

Each new database container joins a named bridge network owned by its
deployment, where it is reachable as `database`. The published database port
remains the port saved in the deployment configuration. Existing containers
adopt the deployment network after an explicit `exasol stop` followed by
`exasol start`. Destroying the deployment removes its network. When the host kernel cannot provide
the network, for example under WSL 2.6, the database starts without it and sidecars are
unavailable; see
[Troubleshooting](troubleshooting.md#podman-could-not-set-up-the-deployment-network-nftables-error).

## Container engine

On Linux and Windows, a local deployment runs on Docker or Podman. The `container_engine` option
chooses which:

- `auto` (the default) uses Docker when it is installed, and otherwise Podman. If Docker Desktop is
  set to Windows containers, `auto` uses Podman instead, and a Podman command installed under the
  name `docker` counts as Podman. A Docker whose daemon is not running still counts, so start
  Docker before deploying or select Podman. With neither engine, `auto` uses Podman on Linux, and
  on Windows asks which of the two to install.
- `docker` or `podman` uses that engine. On Windows, the launcher installs a missing engine after
  approval. It uses an installed Docker as found; if Docker cannot be used, the command fails and
  explains what to check.

```bash
exasol install local --container-engine podman
exasol config set --container-engine docker   # before the first start
```

When the engine `auto` chose for a deployment that has not started cannot be used, for example
because the Docker daemon is not running or the Podman machine cannot start, the launcher states
why and offers the other engine in a terminal, including its installation on Windows. Accepting
saves the other engine as the deployment's `container_engine`. Runs with `--auto-approve` or without
a terminal, and deployments with an explicitly selected engine, keep their engine and fail with
directions to select the other one. On Windows, `auto` passes over a Docker that runs Windows
containers and states why it uses Podman.

A deployment keeps the engine it first started on, even if Docker is installed or removed later.
Deployments created by earlier launcher versions keep using Podman. To change the engine of a
started deployment, destroy it first, which deletes its data. `exasol diag local` reports the
engine a deployment uses; `exasol config get` reports the configured choice.

A Docker deployment uses your current Docker context. Keep using the same context for the
deployment, because a different one points the launcher at a daemon without its containers.

When your home directory is on a network filesystem such as NFS, keep a local deployment on a local
disk with `--deployment-dir`, for example `exasol install local --deployment-dir /srv/exasol`.
Docker's daemon runs as root and often cannot read a network home directory, and rootless Podman
needs its image storage, `graphroot` in `~/.config/containers/storage.conf`, on a local disk.
Launcher locks need a local folder of their own; see
[Deployments on a network filesystem](troubleshooting.md#deployments-on-a-network-filesystem).

### Docker behaviour

- **Reboots:** Docker restarts a running deployment's database and sidecars when its daemon starts
  again, for example after a reboot. This applies once the deployment has been stopped and started
  again with `exasol stop` and `exasol start` after `install` or `deploy`. A sidecar whose
  `restartPolicy` is `OnFailure` or `Never` stays stopped until the next `exasol start`. A
  deployment you stopped stays stopped. While the daemon does not answer, `exasol status` reports
  that the container engine is not answering, and `exasol start` and `exasol stop` fail until it
  answers. On Windows, Docker Desktop starts its engine only after you sign in, and only if it is
  set to start automatically; if a Docker deployment is not running after a reboot, start Docker
  Desktop, then check with `exasol status`. With Podman, a deployment that was running is reported as stopped after a reboot until
  you run `exasol start`.
- **File ownership:** when Docker runs containers as root, the database's files below
  `local/runtime/exa` belong to root. They stay readable, the BucketFS and JDBC directories you
  copy files into stay writable, and `exasol destroy` removes everything without `sudo`. The first
  such destroy downloads a small helper image.
- **Permissions:** membership of the `docker` group grants root-equivalent access to the host.
  Rootless Docker avoids this.
- **Isolation:** UDFs need Docker to run the database container without its default seccomp and
  AppArmor profiles and with the system paths below `/proc` and `/sys` unmasked. On hosts where
  AppArmor restricts unprivileged user namespaces, such as Ubuntu 24.04, rootful Docker also gives
  the database container the `SYS_ADMIN` capability. A compromised database or UDF therefore has
  more access to the host than under Podman, and under rootful Docker that access is root's.
  Rootless Docker limits it to your user.
- **Custom SLCs:** Docker cannot give a script language container a writable overlay, so a
  [custom SLC](udfs.md#install-a-custom-container) must include the directories the UDF sandbox
  mounts into, as official SLCs do.

## Windows host preparation

When a new deployment needs a container engine that is not installed, the launcher can install it
through `winget`. Because this changes shared host state, the launcher displays the exact command
and asks for approval. With `container_engine` set to `auto` and neither engine installed, a single
prompt asks whether to install Podman or Docker Desktop, and the deployment keeps the engine you
choose as its `container_engine`. Docker Desktop requires a paid subscription for larger
organizations; see the [Docker Subscription Service
Agreement](https://www.docker.com/legal/docker-subscription-service-agreement/).

After installing Docker Desktop, the launcher starts it and waits up to 10 minutes for it to run
Linux containers. Accept Docker's agreement if Docker Desktop shows it. If Docker Desktop is not
ready in time, or you press Ctrl+C to stop waiting, finish starting it and run the command again. The launcher does not start a Docker
Desktop it did not install.

For Podman, the launcher also creates or starts Podman's default machine when necessary, without
changing the configuration of an existing machine. Stopping or destroying an Exasol deployment
leaves the shared Podman machine running.

Use `--auto-approve` for unattended preparation; with neither engine installed and `auto`, it
installs Podman. A command that cannot prompt refuses this host change unless the option is
present, unlike other confirmations, which an unattended run approves automatically.

## Next steps

- [Connect to the database](connect.md).
- [Load sample data](load-data.md).
- [Install a script language container](udfs.md) to run UDFs.
- [Manage the deployment lifecycle](manage-deployments.md).

If the local deployment does not behave as expected, see [Troubleshooting](troubleshooting.md).
