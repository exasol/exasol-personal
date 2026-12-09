## 1. Script runtime

- [x] 1.1 Add `go.starlark.net` and a script runtime that loads a preset's
  `preset.star`, calls a lifecycle function with `ctx`, treats an undefined
  function or a missing script as a no-op, and resolves `load("@launcher",
  ...)`. Verify with Go unit tests for a defined function, an undefined
  function and a preset without a script.
- [x] 1.2 Resolve `load("@<name>//<file>")` only against the loading preset's
  declared dependencies, with an error naming an undeclared name. Verify with
  Go unit tests for a declared and an undeclared dependency.
- [x] 1.3 Make primitive errors unwrap to the original Go error, support
  `fail()`, log the Starlark backtrace at debug level, and cancel the script
  thread when the context is cancelled. Verify with Go unit tests for
  `errors.As` through a script, a `fail()` message, the debug backtrace and
  cancellation.

## 2. Host primitives

- [x] 2.1 Add `run` for local commands: argument lists without a shell,
  `shell = True` through `sh -c` or `cmd /c`, the inherited environment plus
  `env`, `check = False` returning code and output, and stopping the child on
  cancellation. Add `host.os`, `host.arch` and `path.join`. Verify with Go
  unit tests, including an argument with spaces and a checked non-zero exit.
- [x] 2.2 Add `log.match`, `log.info` and `log.warn`, and the `log = [...]`
  argument on commands, reusing the regex logger. Patterns compile on
  creation, substitute capture groups, strip a trailing `\r`, and log error
  matches without failing the command. Verify with Go unit tests for each of
  these behaviors.
- [x] 2.3 Add `resource(name)` through the running preset's resource layer and
  `wait.until(predicate, every, timeout)`. Verify with Go unit tests for a
  preset override, the launcher fallback and an expired timeout.

## 3. Composition model

- [x] 3.1 Parse `preset.yaml` (name, description, compatibility, variables,
  dependencies) and derive preset names from their location. Verify with Go
  unit tests for each source kind and for duplicate names.
- [x] 3.2 Expand dependencies: resolve through the dependent's resource layer,
  require a directory, insert before the dependent, keep the first
  occurrence and fail on cycles. Verify with Go unit tests for each rule.
- [x] 3.3 Namespace colliding variable flags with the preset name and a dot.
  Verify with Go unit tests for a unique and a colliding variable.
- [x] 3.4 Merge every preset's `files/` into the deployment's `files/` in
  preset order. Verify with Go unit tests for an override by a later preset
  and for regeneration after a change.
- [x] 3.5 Check compatibility requirements against what all presets of the
  deployment provide. Verify with Go unit tests for a satisfied and an unmet
  requirement.

## 4. Deployment primitives

- [x] 4.1 Add `deployment.set_node`, `deployment.nodes`, `deployment.node` and
  the secrets functions, with validation, atomic writes and masked secret
  values. Verify with Go unit tests for an update, a read after update and an
  invalid node.
- [x] 4.2 Add the `ssh` and `command` access kinds and
  `deployment.set_command`, with transports that open an interactive session
  or run a command, resolving a `command` resource on use. Verify with Go unit
  tests for both kinds, an unknown kind and a missing access.
- [x] 4.3 Add `node.exec` for a command or a preset file on nodes selected by
  name or pattern through their access, with `log = [...]`. Verify with Go
  unit tests using `command` access to a local executable.
- [x] 4.4 Add the `tofu` module: `init` with the lockfile option, `apply` with
  variables, `refresh`, `destroy`, `outputs` and `write_vars`, which writes
  values and JSON variable declarations. Keep the interrupt-and-wait behavior.
  Verify with Go unit tests for `write_vars` output and the lockfile option.
- [x] 4.5 Add the `local` module wrapping `prepare`, `deploy`, `start`, `stop`
  and `destroy` of the local runtime, recording sidecar failures separately
  from the database outcome. Verify with Go unit tests using the existing
  runtime fakes.
- [x] 4.6 Add the `@launcher//tofu.star` and `@launcher//local.star`
  lifecycle libraries. Verify with Go unit tests that load each library and
  run its functions against fake primitives.

## 5. Scripted presets

- [x] 5.1 Add `defaults` to `preset.yaml`, applied when a preset is selected
  alone, and `platforms` to variable declarations, filtering variables by host
  platform. Verify with Go unit tests for a single preset with defaults,
  several presets, and a variable for another platform.
- [x] 5.2 Switch the launcher and every built-in preset to the new model in
  one step, since neither works without the other:
  - Convert built-in presets to `preset.yaml`, `preset.star`, `files/root/`
    and `files/cloudconf/`. Move OpenTofu variables and the local runtime
    settings into the manifests, read the merged `files/` directory in
    cloud-init, and publish nodes and access through `deployment.set_node`
    instead of writing `deployment.json` from OpenTofu. Ubuntu writes its
    variables in `init`, installs through `node.exec` and publishes the
    `container` command. Cloud presets declare `ubuntu` as their default.
  - Accept any number of preset arguments, copy presets and dependencies to
    `presets/<name>/`, record their order in launcher state, run lifecycle
    steps in order with reverse teardown, run `prepare` before recording an
    operation, and merge `files/` before each deploy.
  - Expose variables from every manifest as flags and read configuration from
    persisted values. Run `shell host` and `shell container` through the
    published access. Validate and resolve local settings with
    `local.configure` from the local preset's `init`, record local runtime
    use there, and use that record for MCP, sidecars and local diagnostics.
  - Remove the backend interface and registry, the `install:` task runner
    and the old manifest formats. Update help, `presets list`, `presets
    export` and the CLI reference generator, and regenerate the CLI
    reference.
  - Update the existing Go and launcher tests for the modified
    `preset-resource-layering`, `deployment-reconfiguration`,
    `preset-contextual-help` and `bootstrap-asset-distribution` scenarios, one
    test per scenario.

  Verify that `task all` and `task docs-check` pass, and that `exasol install
  local`, `stop`, `start`, `shell host`, `shell container` and `destroy` work
  on Linux.
- [x] 5.3 Make the lockfile update tool find OpenTofu presets through
  `preset.yaml`. Verify with `task all`.

## 6. Scenario tests

- [x] 6.1 Add launcher tests marked `openspec("preset-scripting")`, one per
  scenario, using test presets whose scripts run local commands. Verify with
  `task tests-launcher`.
- [x] 6.2 Add launcher tests marked `openspec("preset-composition")`, one per
  scenario, using test presets that record the order their functions run in.
  Verify with `task tests-launcher`.
- [x] 6.3 Add tests marked `openspec("node-access")`, one per scenario, using
  `command` access to a local executable and a Go unit test for the SSH
  session. Verify with `task tests-launcher` and `task tests-unit`.

## 7. Documentation

- [x] 7.1 Rewrite `doc/presets.md` for the preset format, lifecycle functions,
  primitives, dependencies, `files/` and node access, and update the preset
  sections of `doc/architecture.md` and `doc/glossary.md`. Verify the links
  resolve.
- [x] 7.2 Update `user-docs/content/presets.md` for multiple presets and preset
  scripts, and add `Added` and `Breaking Changes` entries to `CHANGELOG.md`
  under `Unreleased` with a command example. Verify with `task docs-build`.

## 8. Completion

- [x] 8.1 Check that every ADDED and MODIFIED scenario maps to exactly one
  test, and run `openspec validate add-preset-scripting --strict`.
- [x] 8.2 Sync the delta specs into `openspec/specs/` and archive the change.
  Verify with `openspec validate --strict` on the synced specs.
