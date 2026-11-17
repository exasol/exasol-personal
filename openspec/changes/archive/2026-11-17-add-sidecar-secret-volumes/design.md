## Context

A sidecar's saved definition names its connection values through `valueFrom.secretKeyRef` on the launcher-owned `exasol-database` source, and the launcher resolves them when it creates the container. Resolved values reach the engine through an environment file that is removed after creation, but the engine copies every variable into the container's configuration. The applied-definition label is a SHA-256 over the resolved container, password included, and reconciliation recreates a container when that label changes, which is how a rotated password reaches a running sidecar.

Saved definitions stay authoritative when the catalog changes. Neither engine can set an environment variable that inspection does not show: Docker offers secrets only to Swarm services, and Podman 4.9 shows environment secrets in `podman inspect`. Since release 2.3, the `exasol/mcp-server` image has no shell and runs as a non-root user.

## Decisions

1. **The definition declares how it receives a value.**

   An environment reference receives the value in the container's configuration, as before. A secret volume receives it as a file that the application reads itself. The launcher cannot tell from an image whether its application reads files, so it follows the definition. Exporting copied files into the environment through a `/bin/sh` entrypoint was rejected because it fails for images without a shell, including current MCP server releases.

2. **Secret volumes follow the Kubernetes pod shape.**

   `volumes` sit beside `container`, as they do in a pod, and the container mounts them through `volumeMounts`. A volume supports a `secret` with `secretName`, `items` of `key` and relative `path`, and `optional`; without items every key becomes a file named after it. This keeps saved definitions usable with Kubernetes and needs no launcher-specific vocabulary.

3. **Volume files are bind-mounted from the deployment directory.**

   The launcher writes each volume's items into a folder below the deployment's owner-only sidecar directory and bind-mounts that folder read-only, with SELinux relabelling, as it does with the database's bootstrap password file. The files are readable by every user the container runs as, while the owner-only directory above them keeps other host users out, so images that run as a non-root user can read them. Mounting a folder rather than single files lets a rewritten file reach a new container. The folders stay while the sidecar is desired, because a restarted process reads them again, and are removed with the sidecar or when reconciliation finds it no longer desired. Owner-only files were rejected because only the container's root user could read them. Copying the files into a created container before starting it was rejected because it needs separate create, copy, and start steps. Mapping the container's user to the host user, which writable sidecar folders need, is unnecessary for read-only secrets.

4. **The label omits sensitive values, and an applied record tracks them.**

   The applied-definition label replaces sensitive environment values with a placeholder and covers the volume declarations but not their contents. After a container starts, the launcher keeps an owner-only record of a digest of the sensitive environment values and file contents it received, removed with the container and when its sidecar is no longer desired. Reconciliation and status treat a container as current only when its label matches and the record matches the current values. Labels of definitions without sensitive values or volumes keep their previous form, so an upgrade recreates only sidecars that use the password. A keyed hash in the label was rejected because the key would need storage and rotation of its own.

5. **Saved definitions move to secret volumes when users re-enable them.**

   Existing definitions keep their environment references, and the documentation names `exasol sidecar disable <name> --remove` and `exasol sidecar enable <name>` to adopt a newer catalog template. The bundled MCP entry moves to a secret volume once the MCP server reads its password from a file, which is outside this change.

## Risks

- [Sidecars that pass the password as an environment variable stay inspectable] → The user documentation recommends secret volumes and describes the migration.
- [The password is also kept in a file in the deployment directory] → The directory above it is owner-only, as for `secrets.json`, which holds the same value.
- [The upgrade recreates running sidecars that reference the password] → Status reports reconciliation as pending until the next start.
