// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/resource"
	"github.com/exasol/exasol-personal/internal/resource/resourcetest"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func testResolverContext(t *testing.T, spec resource.ResourceSpec) context.Context {
	t.Helper()

	return resourcetest.NewResolverContext(t, spec)
}

func TestResourceContextWithoutSpecificationKeepsLauncherResources(t *testing.T) {
	t.Parallel()

	// Given
	presetDir := t.TempDir()
	resourceDir := t.TempDir()
	ctx := testResolverContext(t, resource.ResourceSpec{
		"tool": {Artifact: map[string]resource.ArtifactSpec{
			"any": {URL: "file://" + resourceDir},
		}},
	})

	// When
	layered, resolvedDir, err := ResourceContext(ctx, Infrastructure, PresetRef{Path: presetDir})
	var resolvedResource string
	if err == nil {
		resolvedResource, err = resource.FromContext(layered).Resolve(layered, "tool")
	}

	// Then
	if err != nil {
		t.Fatalf("resolve launcher resource: %v", err)
	}
	if resolvedDir != presetDir {
		t.Fatalf("preset directory = %q, want %q", resolvedDir, presetDir)
	}
	if resolvedResource != resourceDir {
		t.Fatalf("resource = %q, want %q", resolvedResource, resourceDir)
	}
}

//nolint:paralleltest // The process-wide logger must capture the warning.
func TestResourceContextIgnoresInvalidSpecificationWithWarning(t *testing.T) {
	// Given
	presetDir := t.TempDir()
	resourceDir := t.TempDir()
	writePresetSpec(t, presetDir, "tool: [")
	var logs bytes.Buffer
	originalLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(originalLogger)
	ctx := testResolverContext(t, resource.ResourceSpec{
		"tool": {Artifact: map[string]resource.ArtifactSpec{
			"any": {URL: "file://" + resourceDir},
		}},
	})

	// When
	layered, _, err := ResourceContext(ctx, Infrastructure, PresetRef{Path: presetDir})
	var resolvedResource string
	if err == nil {
		resolvedResource, err = resource.FromContext(layered).Resolve(layered, "tool")
	}

	// Then
	if err != nil {
		t.Fatalf("resolve launcher resource: %v", err)
	}
	if resolvedResource != resourceDir {
		t.Fatalf("resource = %q, want %q", resolvedResource, resourceDir)
	}
	logText := logs.String()
	if !strings.Contains(logText, "invalid preset resource specification") ||
		!strings.Contains(logText, presetDir) {
		t.Fatalf("warning = %q, want invalid specification and preset", logText)
	}
}

//nolint:paralleltest // The process-wide logger must capture each directive warning.
func TestResourceContextIgnoresBuildDirectivesWithWarnings(t *testing.T) {
	for _, directive := range []struct {
		name  string
		value string
	}{
		{name: "embed", value: "true"},
		{name: "glob", value: `"*"`},
	} {
		t.Run(directive.name, func(t *testing.T) {
			// Given
			presetDir := t.TempDir()
			resourceDir := t.TempDir()
			spec := fmt.Sprintf(
				"tool:\n  %s: %s\n  artifact:\n    any:\n      url: file://%s\n",
				directive.name, directive.value, resourceDir,
			)
			writePresetSpec(t, presetDir, spec)
			var logs bytes.Buffer
			originalLogger := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			defer slog.SetDefault(originalLogger)
			ctx := testResolverContext(t, resource.ResourceSpec{})

			// When
			layered, _, err := ResourceContext(ctx, Infrastructure, PresetRef{Path: presetDir})
			if err == nil {
				_, err = resource.FromContext(layered).Resolve(layered, "tool")
			}

			// Then
			if err != nil {
				t.Fatalf("resolve resource: %v", err)
			}
			if logText := logs.String(); !strings.Contains(logText, "directive="+directive.name) ||
				!strings.Contains(logText, presetDir) {
				t.Fatalf("warning = %q, want directive and preset", logText)
			}
		})
	}
}

func TestPresetDir_UnknownInfrastructureNameReturnsErrUnknownInfrastructure(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t, resource.ResourceSpec{})

	// When
	_, err := presetDir(ctx, Infrastructure, "this-preset-does-not-exist")
	// Then
	if !errors.Is(err, ErrUnknownInfrastructure) {
		t.Fatalf("expected ErrUnknownInfrastructure, got %v", err)
	}
}

func TestResourceContextOverridesLauncherResourcesTemporarily(t *testing.T) {
	t.Parallel()

	// Given
	const baseContent = "launcher"
	const overrideContent = "preset"
	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter, request *http.Request,
	) {
		if request.URL.Path == "/base" {
			_, _ = writer.Write([]byte(baseContent))
		} else {
			_, _ = writer.Write([]byte(overrideContent))
		}
	}))
	defer server.Close()
	presetDir := t.TempDir()
	writePresetSpec(t, presetDir, fmt.Sprintf(
		"tool:\n  artifact:\n    any:\n      url: %s/override\n      sha256: %x\n",
		server.URL, sha256.Sum256([]byte(overrideContent)),
	))
	ctx := testResolverContext(t, resource.ResourceSpec{
		"tool": {Artifact: map[string]resource.ArtifactSpec{
			"any": {
				URL:    server.URL + "/base",
				Sha256: fmt.Sprintf("%x", sha256.Sum256([]byte(baseContent))),
			},
		}},
	})

	// When
	layered, _, err := ResourceContext(ctx, Infrastructure, PresetRef{Path: presetDir})
	if err != nil {
		t.Fatalf("build preset resource context: %v", err)
	}
	overridden, err := resource.FromContext(layered).Resolve(layered, "tool")
	if err != nil {
		t.Fatalf("resolve overridden resource: %v", err)
	}
	base, err := resource.FromContext(ctx).Resolve(ctx, "tool")
	if err != nil {
		t.Fatalf("resolve base resource: %v", err)
	}

	// Then
	if overridden == base {
		t.Fatalf("override and launcher resource shared %q", overridden)
	}
	for path, want := range map[string]string{overridden: overrideContent, base: baseContent} {
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read resource: %v", readErr)
		}
		if string(content) != want {
			t.Fatalf("resource %q contains %q, want %q", path, content, want)
		}
	}
}

func TestResourceContextKeepsPresetLayersIsolated(t *testing.T) {
	t.Parallel()

	// Given
	infrastructureDir := t.TempDir()
	installationDir := t.TempDir()
	infrastructureTool := t.TempDir()
	installationTool := t.TempDir()
	launcherTool := t.TempDir()
	for dir, tool := range map[string]string{
		infrastructureDir: infrastructureTool,
		installationDir:   installationTool,
	} {
		writePresetSpec(t, dir, "tool:\n  artifact:\n    any:\n      url: file://"+tool+"\n")
	}
	base := testResolverContext(t, resource.ResourceSpec{
		"infrastructure-presets/custom": memberDef(infrastructureDir),
		"installation-presets/custom":   memberDef(installationDir),
		"launcher-tool":                 memberDef(launcherTool),
	})

	for kind, want := range map[PresetKind]string{
		Infrastructure: infrastructureTool,
		Installation:   installationTool,
	} {
		// When
		layered, _, err := ResourceContext(base, kind, PresetRef{Name: "custom"})
		if err != nil {
			t.Fatalf("add preset resources: %v", err)
		}
		got, err := resource.FromContext(layered).Resolve(layered, "tool")
		if err != nil {
			t.Fatalf("resolve preset resource: %v", err)
		}
		inherited, err := resource.FromContext(layered).Resolve(layered, "launcher-tool")
		if err != nil {
			t.Fatalf("resolve launcher resource: %v", err)
		}

		// Then
		if got != want || inherited != launcherTool {
			t.Fatalf(
				"tool = %q, launcher-tool = %q, want %q and %q",
				got, inherited, want, launcherTool,
			)
		}
	}
}

//nolint:paralleltest // Working directory changes process-wide state.
func TestResourceContextResolvesRelativeLocationsFromPresetDirectory(t *testing.T) {
	// Given
	presetDir := t.TempDir()
	resourceDir := filepath.Join(presetDir, "resource")
	if err := os.Mkdir(resourceDir, 0o700); err != nil {
		t.Fatalf("create resource directory: %v", err)
	}
	writePresetSpec(t, presetDir, "tool:\n  artifact:\n    any:\n      url: resource\n")
	ctx := testResolverContext(t, resource.ResourceSpec{})

	for range 2 {
		t.Chdir(t.TempDir())

		// When
		layered, _, err := ResourceContext(ctx, Infrastructure, PresetRef{Path: presetDir})
		if err != nil {
			t.Fatalf("build preset resource context: %v", err)
		}
		path, err := resource.FromContext(layered).Resolve(layered, "tool")
		// Then
		if err != nil {
			t.Fatalf("resolve preset resource: %v", err)
		}
		if path != resourceDir {
			t.Errorf("resolved path = %q, want %q", path, resourceDir)
		}
	}
}

func TestResourceContextResolvesARevisionOfARelativeGitRepository(t *testing.T) {
	t.Parallel()

	// Given
	presetDir := t.TempDir()
	repoDir := filepath.Join(presetDir, "repo")
	repo, err := git.PlainInit(repoDir, false)
	if err != nil {
		t.Fatalf("initialize repository: %v", err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatalf("open worktree: %v", err)
	}
	for _, version := range []string{"v1", "v2"} {
		if err := os.WriteFile(
			filepath.Join(repoDir, "version"),
			[]byte(version),
			0o600,
		); err != nil {
			t.Fatalf("write version: %v", err)
		}
		if _, err := worktree.Add("version"); err != nil {
			t.Fatalf("stage version: %v", err)
		}
		hash, err := worktree.Commit(version, &git.CommitOptions{Author: &object.Signature{
			Name: "Test", Email: "test@example.com", When: time.Unix(1, 0),
		}})
		if err != nil {
			t.Fatalf("commit version: %v", err)
		}
		if _, err := repo.CreateTag(version, hash, nil); err != nil {
			t.Fatalf("tag version: %v", err)
		}
	}
	writePresetSpec(t, presetDir,
		"tool:\n  artifact:\n    any:\n      url: ./repo\n      ref: v1\n")
	ctx := testResolverContext(t, resource.ResourceSpec{})

	// When
	layered, _, err := ResourceContext(ctx, Infrastructure, PresetRef{Path: presetDir})
	if err != nil {
		t.Fatalf("build preset resource context: %v", err)
	}
	path, err := resource.FromContext(layered).Resolve(layered, "tool")
	// Then
	if err != nil {
		t.Fatalf("resolve preset resource: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(path, "version"))
	if err != nil {
		t.Fatalf("read resolved version: %v", err)
	}
	if string(content) != "v1" {
		t.Errorf("resolved version = %q, want v1", content)
	}
}

func TestPresetDir_UnknownInstallationNameReturnsErrUnknownInstallation(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t, resource.ResourceSpec{})

	// When
	_, err := presetDir(ctx, Installation, "this-preset-does-not-exist")
	// Then
	if !errors.Is(err, ErrUnknownInstallation) {
		t.Fatalf("expected ErrUnknownInstallation, got %v", err)
	}
}

func TestListEmbeddedPresets_ReturnsNamesDeclaredUnderKind(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t, resource.ResourceSpec{
		infrastructurePresetsResource + "/aws":   memberDef(t.TempDir()),
		infrastructurePresetsResource + "/azure": memberDef(t.TempDir()),
	})

	// When
	names := ListEmbeddedPresets(ctx, Infrastructure)
	// Then
	if len(names) != 2 || names[0] != "aws" || names[1] != "azure" {
		t.Fatalf("expected [aws azure], got %v", names)
	}
}

func TestListEmbeddedPresets_EmptyForKindWithNoMembers(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t, resource.ResourceSpec{})

	// When
	names := ListEmbeddedPresets(ctx, Infrastructure)
	// Then
	if len(names) != 0 {
		t.Fatalf("expected no preset names, got %v", names)
	}
}

func TestWriteDir_NamedPresetCopiesResolvedDirectory(t *testing.T) {
	t.Parallel()

	// Given
	srcDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcDir, "aws"), 0o700); err != nil {
		t.Fatalf("failed to create fixture subdirectory: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(srcDir, "aws", "infrastructure.yaml"),
		[]byte("content"),
		0o600,
	); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}
	ctx := testResolverContext(t, resource.ResourceSpec{
		infrastructurePresetsResource + "/aws": memberDef(filepath.Join(srcDir, "aws")),
	})
	outDir := filepath.Join(t.TempDir(), "out")

	// When
	err := WriteDir(ctx, Infrastructure, PresetRef{Name: "aws"}, outDir)
	// Then
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "infrastructure.yaml")); err != nil {
		t.Fatalf("expected copied file to exist, got %v", err)
	}
}

func TestWriteDir_UnknownNamedPresetReturnsErrUnknownInfrastructure(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t, resource.ResourceSpec{})

	// When
	err := WriteDir(ctx, Infrastructure, PresetRef{Name: "does-not-exist"}, t.TempDir())
	// Then
	if !errors.Is(err, ErrUnknownInfrastructure) {
		t.Fatalf("expected ErrUnknownInfrastructure, got %v", err)
	}
}

func TestWriteDir_PathPresetCopiesDirectoryDirectly(t *testing.T) {
	t.Parallel()

	// Given
	srcDir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(srcDir, "installation.yaml"),
		[]byte("content"),
		0o600,
	); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}
	ctx := testResolverContext(t, resource.ResourceSpec{})
	outDir := filepath.Join(t.TempDir(), "out")

	// When
	err := WriteDir(ctx, Installation, PresetRef{Path: srcDir}, outDir)
	// Then
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "installation.yaml")); err != nil {
		t.Fatalf("expected copied file to exist, got %v", err)
	}
}

func TestWriteDir_ResolutionFailurePropagatesInsteadOfReportingUnknownPreset(t *testing.T) {
	t.Parallel()

	// Given
	ctx := testResolverContext(t, resource.ResourceSpec{
		infrastructurePresetsResource + "/aws": memberDef(
			filepath.Join(t.TempDir(), "does-not-exist"),
		),
	})

	// When
	err := WriteDir(ctx, Infrastructure, PresetRef{Name: "aws"}, t.TempDir())
	// Then
	if err == nil {
		t.Fatal("expected an error, got none")
	}
	if errors.Is(err, ErrUnknownInfrastructure) {
		t.Fatalf("expected the underlying resolution error, got the unknown-preset sentinel: %v",
			err)
	}
}

func TestReadInfrastructureFile_RejectsPathEscapingThePresetDirectory(t *testing.T) {
	t.Parallel()

	// Given
	presetsRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(presetsRoot, "aws"), 0o700); err != nil {
		t.Fatalf("failed to create fixture subdirectory: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(presetsRoot, "secret.txt"), []byte("outside the preset"), 0o600,
	); err != nil {
		t.Fatalf("failed to write fixture file: %v", err)
	}
	ctx := testResolverContext(t, resource.ResourceSpec{
		infrastructurePresetsResource + "/aws": memberDef(filepath.Join(presetsRoot, "aws")),
	})

	// When
	_, err := ReadInfrastructureFile(ctx, "aws", "../secret.txt")
	// Then
	if err == nil {
		t.Fatal("expected an error for a relPath escaping the preset directory, got none")
	}
}

func TestWriteSharedDir_WritesSharedAssets(t *testing.T) {
	t.Parallel()

	// Given
	ctx := resourcetest.NewContext(t)
	outDir := t.TempDir()

	// When
	if err := WriteSharedDir(ctx, outDir); err != nil {
		t.Fatalf("WriteSharedDir: %v", err)
	}

	// Then
	for _, name := range []string{"eula.txt", "sample.sql"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Fatalf("expected %s in the deployment directory: %v", name, err)
		}
	}
}

func writePresetSpec(t *testing.T, presetDir, spec string) {
	t.Helper()
	if err := os.WriteFile(
		filepath.Join(presetDir, resourceSpecFilename), []byte(spec), 0o600,
	); err != nil {
		t.Fatalf("write resource specification: %v", err)
	}
}

func memberDef(dir string) resource.ResourceDefinition {
	return resource.ResourceDefinition{
		Artifact: map[string]resource.ArtifactSpec{"any": {URL: dir}},
	}
}
