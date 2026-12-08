// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/presets"
	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/resource/resourcetest"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func TestResolvePreset_LocalGitWorktreeWithRef(t *testing.T) {
	t.Parallel()

	// Given
	repoDir := t.TempDir()
	repo, err := git.PlainInit(repoDir, false)
	if err != nil {
		t.Fatalf("initialize repository: %v", err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatalf("open worktree: %v", err)
	}
	manifestPath := filepath.Join(repoDir, presets.InfrastructureManifestFilename)
	commit := func(content string) {
		t.Helper()
		if err := os.WriteFile(manifestPath, []byte(content), 0o600); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
		if _, err := worktree.Add(presets.InfrastructureManifestFilename); err != nil {
			t.Fatalf("stage manifest: %v", err)
		}
		_, err := worktree.Commit("preset", &git.CommitOptions{Author: &object.Signature{
			Name: "Test", Email: "test@example.com", When: time.Unix(1, 0),
		}})
		if err != nil {
			t.Fatalf("commit manifest: %v", err)
		}
	}
	commit("name: main\n")
	if err := worktree.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName("feature"), Create: true,
	}); err != nil {
		t.Fatalf("create feature branch: %v", err)
	}
	commit("name: feature\n")
	if err := worktree.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName("master"),
	}); err != nil {
		t.Fatalf("restore default branch: %v", err)
	}
	resolver := newPresetResolver(t)

	// When
	ref, err := ResolvePreset(
		resourcetest.UnlockedContext(),
		resolver,
		repoDir+"@feature",
		presets.PresetTypeInfrastructure,
	)
	if err != nil {
		t.Fatalf("resolve preset: %v", err)
	}

	// Then
	manifest, err := os.ReadFile(filepath.Join(ref.Path, presets.InfrastructureManifestFilename))
	if err != nil {
		t.Fatalf("read resolved manifest: %v", err)
	}
	if string(manifest) != "name: feature\n" {
		t.Fatalf("manifest = %q, want feature branch", manifest)
	}
}

func newPresetResolver(t *testing.T) *resource.Resolver {
	t.Helper()

	resolver, err := resource.New(resource.Options{
		Definitions: resource.ResourceSpec{},
		CacheRoot:   t.TempDir(),
		Platform:    resource.Platform{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH},
	})
	if err != nil {
		t.Fatalf("create resolver: %v", err)
	}

	return resolver
}

func TestResolvePreset_FileDirectory(t *testing.T) {
	t.Parallel()

	// Given
	presetDir := t.TempDir()
	manifestPath := filepath.Join(presetDir, presets.InfrastructureManifestFilename)
	if err := os.WriteFile(manifestPath, []byte("kind: infrastructure"), 0o600); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	resolver := newPresetResolver(t)

	// When
	ref, err := ResolvePreset(
		resourcetest.UnlockedContext(),
		resolver,
		"file://"+presetDir,
		presets.PresetTypeInfrastructure,
	)
	// Then
	if err != nil {
		t.Fatalf("expected resolution to succeed, got %v", err)
	}
	if ref.Path != presetDir {
		t.Fatalf("expected path to be preset directory %q, got %q", presetDir, ref.Path)
	}
}

func TestResolvePreset_FileDirectoryMissingManifestReturnsError(t *testing.T) {
	t.Parallel()

	// Given
	presetDir := t.TempDir()

	resolver := newPresetResolver(t)

	// When
	_, err := ResolvePreset(
		resourcetest.UnlockedContext(),
		resolver,
		"file://"+presetDir,
		presets.PresetTypeInfrastructure,
	)

	// Then
	if err == nil || !strings.Contains(err.Error(), "does not contain the expected") {
		t.Fatalf("expected manifest-missing error, got %v", err)
	}
}

func TestResolvePreset_FileDirectoryWithFragmentResolvesSubdirectory(t *testing.T) {
	t.Parallel()

	// Given — a preset root containing a subdirectory with the manifest.
	presetRoot := t.TempDir()
	subDir := filepath.Join(presetRoot, "infra", "aws")
	if err := os.MkdirAll(subDir, 0o750); err != nil {
		t.Fatalf("failed to create sub directory: %v", err)
	}
	manifestPath := filepath.Join(subDir, presets.InfrastructureManifestFilename)
	if err := os.WriteFile(manifestPath, []byte("kind: infrastructure"), 0o600); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	resolver := newPresetResolver(t)
	// When
	ref, err := ResolvePreset(
		resourcetest.UnlockedContext(),
		resolver,
		"file://"+presetRoot+"#infra/aws",
		presets.PresetTypeInfrastructure,
	)
	// Then
	if err != nil {
		t.Fatalf("expected resolution to succeed, got %v", err)
	}
	if ref.Path != subDir {
		t.Fatalf("expected path %q, got %q", subDir, ref.Path)
	}
}

func TestResolvePreset_FileArchiveWithFragmentResolvesSubdirectory(t *testing.T) {
	t.Parallel()

	// Given — an archive that contains multiple presets under distinct subpaths.
	fixtureDir := t.TempDir()
	archivePath := writePresetTarGz(t, fixtureDir, "presets.tar.gz", map[string]string{
		"infra/aws/" + presets.InfrastructureManifestFilename:         "name: aws",
		"infra/azure/" + presets.InfrastructureManifestFilename:       "name: azure",
		"installation/ubuntu/" + presets.InstallationManifestFilename: "name: ubuntu",
	})

	resolver := newPresetResolver(t)

	// When — resolve the "aws" preset via a fragment
	ref, err := ResolvePreset(
		resourcetest.UnlockedContext(),
		resolver,
		"file://"+archivePath+"#infra/aws",
		presets.PresetTypeInfrastructure,
	)
	// Then
	if err != nil {
		t.Fatalf("expected resolution to succeed, got %v", err)
	}
	if !strings.HasSuffix(ref.Path, filepath.Join("infra", "aws")) {
		t.Fatalf("expected resolved path to end with infra/aws, got %q", ref.Path)
	}
	manifestPath := filepath.Join(ref.Path, presets.InfrastructureManifestFilename)
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected manifest in resolved subdirectory, got %v", err)
	}
}

func TestResolvePreset_FileArchiveFragmentPointingAtNonPresetSubdirReturnsError(t *testing.T) {
	t.Parallel()

	// Given — a subdir exists but lacks the required manifest.
	fixtureDir := t.TempDir()
	archivePath := writePresetTarGz(t, fixtureDir, "presets.tar.gz", map[string]string{
		"infra/aws/README.md": "no manifest here",
	})

	resolver := newPresetResolver(t)

	// When
	_, err := ResolvePreset(
		resourcetest.UnlockedContext(),
		resolver,
		"file://"+archivePath+"#infra/aws",
		presets.PresetTypeInfrastructure,
	)
	// Then
	if err == nil || !strings.Contains(err.Error(), "does not contain the expected") {
		t.Fatalf("expected manifest-missing error, got %v", err)
	}
}

func TestResolvePreset_LocationIdentitySurvivesContentChange(t *testing.T) {
	t.Parallel()

	// Given
	fixtureDir := t.TempDir()
	manifest := "infra/" + presets.InfrastructureManifestFilename
	archivePath := writePresetTarGz(t, fixtureDir, "preset.tar.gz", map[string]string{
		manifest: "name: first",
	})
	resolver := newPresetResolver(t)
	uri := "file://" + archivePath + "#infra"
	first := resolveInfrastructurePresetOrFail(t, resolver, uri)
	writePresetTarGz(t, fixtureDir, "preset.tar.gz", map[string]string{
		manifest: "name: second, with longer content",
	})

	// When
	second := resolveInfrastructurePresetOrFail(t, resolver, uri)

	// Then
	if first.Path == second.Path {
		t.Fatalf("expected changed content to resolve to a new path, got %q twice", first.Path)
	}
	want := "path:" + canonicalPathOrFail(t, archivePath) + "#infra"
	if first.Identity != want || second.Identity != want {
		t.Fatalf("identities = %q, %q, want %q", first.Identity, second.Identity, want)
	}
}

func TestResolvePreset_EquivalentLocalLocationsShareIdentity(t *testing.T) {
	t.Parallel()

	// Given
	fixtureDir := t.TempDir()
	archivePath := writePresetTarGz(t, fixtureDir, "presets.tar.gz", map[string]string{
		"infra/" + presets.InfrastructureManifestFilename: "name: aws",
	})
	resolver := newPresetResolver(t)
	want := "path:" + canonicalPathOrFail(t, archivePath) + "#infra"

	for _, uri := range []string{
		archivePath + "#infra",
		"file://" + archivePath + "#infra/",
		archivePath + "#infra%2F",
	} {
		// When
		ref := resolveInfrastructurePresetOrFail(t, resolver, uri)

		// Then
		if ref.Identity != want {
			t.Errorf("identity of %q = %q, want %q", uri, ref.Identity, want)
		}
	}
}

func TestResolvePreset_RemoteLocationIdentityIsTheLocation(t *testing.T) {
	t.Parallel()

	// Given
	descriptor := resource.ParseURI("git+https://example.com/org/repo@v1#infra/aws/")

	// When
	identity := sourceIdentity(descriptor, "/cache/artifacts/abc/repo/infra/aws")

	// Then
	if want := "uri:git+https://example.com/org/repo@v1#infra/aws"; identity != want {
		t.Fatalf("identity = %q, want %q", identity, want)
	}
}

func resolveInfrastructurePresetOrFail(
	t *testing.T, resolver *resource.Resolver, uri string,
) PresetRef {
	t.Helper()

	ref, err := ResolvePreset(
		resourcetest.UnlockedContext(),
		resolver,
		uri,
		presets.PresetTypeInfrastructure,
	)
	if err != nil {
		t.Fatalf("expected %q to resolve, got %v", uri, err)
	}

	return ref
}

func canonicalPathOrFail(t *testing.T, path string) string {
	t.Helper()

	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve symlinks of %s: %v", path, err)
	}

	return canonical
}

// writePresetTarGz creates a .tar.gz with the given path→content entries and
// returns the archive path. Only regular-file headers are written; nested
// paths rely on the extractor creating parent directories on demand.
func writePresetTarGz(t *testing.T, dir, name string, entries map[string]string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	outputFile, err := os.Create(path)
	if err != nil {
		t.Fatalf("create fixture: %v", err)
	}
	gzipWriter := gzip.NewWriter(outputFile)
	tarWriter := tar.NewWriter(gzipWriter)

	for entryName, content := range entries {
		if err := tarWriter.WriteHeader(&tar.Header{
			Name:     entryName,
			Mode:     0o644,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatalf("tar header %q: %v", entryName, err)
		}
		if _, err := tarWriter.Write([]byte(content)); err != nil {
			t.Fatalf("tar payload %q: %v", entryName, err)
		}
	}

	if err := tarWriter.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	if err := outputFile.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}

	return path
}
