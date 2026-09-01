// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build !(darwin && amd64) && !(darwin && arm64) && !(linux && amd64) && !(linux && arm64) && !(windows && amd64)

package embedded

import "embed"

// A platform the launcher does not ship for still compiles, and every resource
// lookup on it reports that no data was generated.
var platform embed.FS

const platformDir = "."
