// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build darwin && amd64

package embedded

import "embed"

// all: includes the tracked .gitignore, keeping empty output embeddable.
//
//go:embed all:data/darwin_amd64
var platform embed.FS

const platformDir = "data/darwin_amd64"
