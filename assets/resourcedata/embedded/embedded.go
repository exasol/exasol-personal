// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package embedded

//go:generate go run ../../../tools/resourceembedder

import "io/fs"

const resolvedSpecName = "resolved.yaml"

// Blobs serves the target platform's embedded data.
func Blobs() fs.FS {
	sub, err := fs.Sub(platform, platformDir)
	if err != nil {
		// platformDir is a compile-time constant of the embed directive above it.
		panic(err)
	}

	return sub
}

// ResolvedSpec is empty until generation has run for the target platform.
func ResolvedSpec() []byte {
	data, _ := fs.ReadFile(Blobs(), resolvedSpecName)

	return data
}
