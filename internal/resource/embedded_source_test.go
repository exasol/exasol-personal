// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package resource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func embeddedResolver(t *testing.T, spec string, blobs fstest.MapFS) *Resolver {
	t.Helper()

	resolver, err := New(Options{
		Spec:      []byte(spec),
		Blobs:     blobs,
		CacheRoot: t.TempDir(),
		Platform:  Platform{GOOS: "linux", GOARCH: "amd64"},
	})
	if err != nil {
		t.Fatalf("failed to build a resolver: %v", err)
	}

	return resolver
}

func TestEmbeddedSource_ResolvesWithoutNetworkAccess(t *testing.T) {
	t.Parallel()

	// Given
	payload := []byte("embedded payload")
	resolver := embeddedResolver(t, `
tool:
  artifact:
    any:
      url: embedded://blobs/tool.bin
      sha256: `+sha256OfBytes(payload)+`
      download_path: tool.bin
`, fstest.MapFS{"blobs/tool.bin": {Data: payload}})

	// When
	path, err := resolver.Resolve(context.Background(), "tool")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	// Then
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read resolved artifact: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("resolved content = %q, want %q", got, payload)
	}
}

func TestEmbeddedSource_MissingDataIsAHardFailure(t *testing.T) {
	t.Parallel()

	// Given
	resolver := embeddedResolver(t, `
tool:
  artifact:
    any:
      url: embedded://blobs/absent.bin
      sha256: `+strings.Repeat("a", 64)+`
      download_path: absent.bin
`, fstest.MapFS{})

	// When
	_, err := resolver.Resolve(context.Background(), "tool")

	// Then
	if err == nil {
		t.Fatal("expected resolution to fail")
	}
	if !strings.Contains(err.Error(), "no embedded data") {
		t.Fatalf("expected a missing-data error, got %v", err)
	}
}

func TestEmbeddedSource_OtherSourcesNeverConsultEmbeddedData(t *testing.T) {
	t.Parallel()

	// Given
	resolver := embeddedResolver(t, `
tool:
  artifact:
    any:
      url: file:///nonexistent/tool.bin
`, fstest.MapFS{"blobs/tool.bin": {Data: []byte("embedded payload")}})

	// When
	_, err := resolver.Resolve(context.Background(), "tool")

	// Then
	if err == nil {
		t.Fatal("expected resolution to fail rather than use embedded data")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("expected the local source's own error, got %v", err)
	}
}

func TestEmbeddedSource_DifferentContentResolvesToDistinctEntries(t *testing.T) {
	t.Parallel()

	// Given
	cacheRoot := t.TempDir()
	resolve := func(payload []byte) string {
		t.Helper()

		resolver, err := New(Options{
			Spec: []byte(`
tool:
  artifact:
    any:
      url: embedded://blobs/tool.bin
      sha256: ` + sha256OfBytes(payload) + `
      download_path: tool.bin
`),
			Blobs:     fstest.MapFS{"blobs/tool.bin": {Data: payload}},
			CacheRoot: cacheRoot,
			Platform:  Platform{GOOS: "linux", GOARCH: "amd64"},
		})
		if err != nil {
			t.Fatalf("failed to build a resolver: %v", err)
		}
		path, err := resolver.Resolve(context.Background(), "tool")
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}

		return path
	}

	// When
	first := resolve([]byte("first build"))
	second := resolve([]byte("second build"))

	// Then
	if first == second {
		t.Fatalf("expected distinct cache entries, both were %q", first)
	}
	for path, want := range map[string]string{first: "first build", second: "second build"} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %q: %v", path, err)
		}
		if string(got) != want {
			t.Fatalf("entry %q holds %q, want %q", path, got, want)
		}
	}
}

func TestEmbeddedSource_ArchiveIsExtracted(t *testing.T) {
	t.Parallel()

	// Given
	archive := tarGzBytes(t, map[string]string{"launcher": "#!/bin/sh\n"})
	resolver := embeddedResolver(t, `
runner:
  extract: true
  artifact:
    any:
      url: embedded://blobs/runner.tar.gz
      sha256: `+sha256OfBytes(archive)+`
      download_path: runner.tar.gz
`, fstest.MapFS{"blobs/runner.tar.gz": {Data: archive}})

	// When
	path, err := resolver.Resolve(context.Background(), "runner")
	// Then
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	launcher := filepath.Join(path, "launcher")
	if _, err := os.Stat(launcher); err != nil {
		t.Fatalf("expected the archive to be extracted, got %v", err)
	}
	if err := os.WriteFile(launcher, []byte("preserved"), filePerm); err != nil {
		t.Fatalf("modify extracted file: %v", err)
	}

	// When
	reusedPath, err := resolver.Resolve(context.Background(), "runner")
	// Then
	if err != nil {
		t.Fatalf("resolve again: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(reusedPath, "launcher"))
	if err != nil {
		t.Fatalf("read reused extraction: %v", err)
	}
	if reusedPath != path || string(content) != "preserved" {
		t.Fatalf("extraction was recreated: path=%q content=%q", reusedPath, content)
	}
}

func tarGzBytes(t *testing.T, entries map[string]string) []byte {
	t.Helper()

	var buf bytes.Buffer
	gzipWriter := gzip.NewWriter(&buf)
	tarWriter := tar.NewWriter(gzipWriter)
	for name, content := range entries {
		header := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(content))}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatalf("write header %s: %v", name, err)
		}
		if _, err := tarWriter.Write([]byte(content)); err != nil {
			t.Fatalf("write body %s: %v", name, err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}

	return buf.Bytes()
}
