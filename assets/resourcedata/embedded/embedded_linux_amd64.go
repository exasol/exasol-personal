// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build linux && amd64

package embedded

import "embed"

// all: includes the tracked .gitignore, keeping empty output embeddable.
//
//go:embed all:data/linux_amd64
var platform embed.FS

const platformDir = "data/linux_amd64"
