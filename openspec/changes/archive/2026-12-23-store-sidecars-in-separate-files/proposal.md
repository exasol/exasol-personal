## Why

A deployment keeps all its custom sidecars in one `sidecars.yaml`, and the
launcher validates that file as a whole. One invalid entry blocks every sidecar
command for the deployment, including commands for sidecars that are correct.
Storing each sidecar in its own file confines a mistake to the sidecar it
belongs to, and gives the upcoming sidecar CLI commands one file per sidecar to
create, update, and delete.

## What Changes

- Each saved sidecar is stored in `sidecars/<name>.yaml` in the deployment
  directory. The file name is the sidecar's name, and a `container.name`
  must repeat it.
- Each file is validated on its own. An invalid file fails operations on its
  sidecar other than removal, which deletes it, with an error naming the file
  and field, and status, list and info report it, while other sidecars work
  normally. Start leaves an invalid sidecar's container as it is.
- An existing `sidecars.yaml` is migrated into per-sidecar files under the
  deployment lock, and deleted last, so an interrupted migration completes on
  the next run. Running sidecars are unaffected.
- **BREAKING** for hand-edited definitions: the definition of a sidecar moves
  from an entry in `sidecars.yaml` to its own file.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `sidecar-configuration`: saved definitions move to one validated file per
  sidecar, and existing `sidecars.yaml` files are migrated.
- `sidecar-lifecycle`: start keeps the container of a sidecar whose file is
  invalid, and removal deletes the sidecar's file, valid or not.

## Impact

- Sidecar configuration reading and writing in the launcher, and every
  operation that reads saved definitions.
- Launcher tests and their sidecar helpers, which write saved definitions
  directly.
- User documentation for custom sidecars, contributor documentation for the
  sidecar format, and the changelog.
