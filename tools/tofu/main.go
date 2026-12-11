// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/exec"

	"github.com/exasol/exasol-personal/assets/resources"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/runtimeartifacts"
)

func main() {
	flag.Parse()

	manager, err := runtimeartifacts.NewResourceManagerWithSpec(resources.ResourcesYAML)
	if err != nil {
		log.Fatal(err)
	}
	ctx := locking.NewContext(context.Background(), locking.NewOSLocker())
	binaryPath, err := manager.Request(ctx, "tofu")
	if err != nil {
		log.Fatal(err)
	}

	cmd := exec.CommandContext(ctx, binaryPath, flag.Args()...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin

	if err := cmd.Run(); err != nil {
		log.Fatal(err)
	}
}
