## 1. Machine ID in identity

- [x] 1.1 Create the `machine-id` file at `exasol init` with the version check enabled, holding the first 32 hex characters of the SHA-256 hash of a random UUID; build new deployments' `identity` as key=value pairs with `machineId` first, and rewrite old positional identities at the automatic version check before sending the ping; let the mock version server report the last received `identity`; add unit and launcher tests, and update the privacy documentation and the changelog entry.
