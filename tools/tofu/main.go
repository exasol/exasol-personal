// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/exec"

	"github.com/exasol/exasol-personal/assets/resourcedata"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/resource"
)

func main() {
	flag.Parse()

	resolver, err := resource.New(resource.Options{Spec: resourcedata.ResourcesYAML})
	if err != nil {
		log.Fatal(err)
	}
	ctx := locking.NewContext(context.Background(), locking.NewOSLocker())
	binaryPath, err := resolver.Resolve(ctx, "tofu")
	if err != nil {
		log.Fatal(err)
	}

	cmd := exec.CommandContext(context.Background(), binaryPath, flag.Args()...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin

	if err := cmd.Run(); err != nil {
		log.Fatal(err)
	}
}
