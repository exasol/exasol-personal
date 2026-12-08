// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

// Package resourcetest builds contexts carrying a resource resolver for tests
// in other packages. The contexts carry a locker that never locks, so tests do
// not create lock files below the user's home directory.
package resourcetest

import (
	"context"
	"runtime"
	"testing"

	"github.com/exasol/exasol-personal/assets/resourcedata/embedded"
	"github.com/exasol/exasol-personal/internal/locking"
	"github.com/exasol/exasol-personal/internal/resource"
)

func NewResolverContext(t *testing.T, spec resource.ResourceSpec) context.Context {
	t.Helper()

	resolver, err := resource.New(resource.Options{
		Definitions: spec,
		CacheRoot:   t.TempDir(),
		Platform:    resource.Platform{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH},
	})
	if err != nil {
		t.Fatalf("failed to build a resolver: %v", err)
	}

	return resource.NewContext(UnlockedContext(), resolver)
}

func NewContext(t *testing.T) context.Context {
	t.Helper()

	resolver, err := resource.New(resource.Options{
		Spec:      embedded.ResolvedSpec(),
		Blobs:     embedded.Blobs(),
		CacheRoot: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("failed to build a resolver: %v", err)
	}

	return resource.NewContext(UnlockedContext(), resolver)
}

// UnlockedContext returns a context carrying a locker that never locks.
func UnlockedContext() context.Context {
	return WithoutLocks(context.Background())
}

// WithoutLocks returns a copy of ctx carrying a locker that never locks.
func WithoutLocks(ctx context.Context) context.Context {
	return locking.NewContext(ctx, locking.NewDisabledLocker())
}
