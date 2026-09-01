// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package resource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func TestIsGitSourceURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		url  string
		want bool
	}{
		{"git@github.com:org/repo.git", true},
		{"git@github.com:org/repo", true},
		{"git://github.com/org/repo.git", true},
		{"https://github.com/org/repo.git", true},
		{"http://github.com/org/repo.git", true},
		{"https://github.com/org/repo", false},
		{"http://example.com/archive.tar.gz", false},
		{"file:///path/to/dir", false},
		{"", false},
	}

	for _, tc := range cases {
		got := IsGitSourceURL(tc.url)
		if got != tc.want {
			t.Errorf("IsGitSourceURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestGitSource_Handles_RemoteURLs(t *testing.T) {
	t.Parallel()

	// Given
	src := &GitSource{}
	cases := map[string]bool{
		"git@github.com:org/repo.git":          true,
		"git@github.com:org/repo":              true,
		"https://github.com/org/repo.git":      true,
		"http://github.com/org/repo.git":       true,
		"git://github.com/org/repo.git":        true,
		"https://github.com/org/repo.git@main": true,
		"git@github.com:org/repo.git@v1.0.0":   true,
		"https://example.com/archive.tar.gz":   false,
		"http://example.com/archive.tar.gz":    false,
		"file:///path/to/dir":                  false,
		"":                                     false,
	}

	for url, want := range cases {
		// When
		got := src.Handles(ParseURI(url).Locator)

		// Then
		if got != want {
			t.Errorf("Handles(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestGitSource_TreatsGitPlusSchemesAsRepositories(t *testing.T) {
	t.Parallel()

	for _, url := range []string{
		"git+https://example.com/repo",
		"git+http://example.com/repo",
		"git+ssh://git@example.com/repo",
		"git+file:///srv/repo",
	} {
		// When
		handled := (&GitSource{}).Handles(Locator{URL: url})
		remote := gitRemoteURL(url)

		// Then
		if !handled {
			t.Errorf("Handles(%q) = false, want true", url)
		}
		if remote != url[len("git+"):] {
			t.Errorf("gitRemoteURL(%q) = %q, want the git+ prefix removed", url, remote)
		}
	}
}

func TestGitAuth_NilForNonSSHURLs(t *testing.T) {
	t.Parallel()

	for _, rawURL := range []string{
		"https://github.com/org/repo.git",
		"http://github.com/org/repo.git",
		"git://github.com/org/repo.git",
		"file:///path/to/repo",
	} {
		auth, err := gitAuth(rawURL)
		if err != nil {
			t.Errorf("gitAuth(%q) unexpected error: %v", rawURL, err)
		}
		if auth != nil {
			t.Errorf("gitAuth(%q) expected nil auth, got %T", rawURL, auth)
		}
	}
}

//nolint:paralleltest // t.Setenv changes process state.
func TestGitAuth_SSHURLsRequireTheSSHAgent(t *testing.T) {
	// Given
	t.Setenv("SSH_AUTH_SOCK", "")

	for _, rawURL := range []string{
		"git@example.com:org/repo.git",
		"git+ssh://git@example.com/org/repo",
	} {
		// When
		_, err := gitAuth(rawURL)

		// Then
		if err == nil {
			t.Errorf("gitAuth(%q) expected an SSH agent error", rawURL)
		}
	}
}

func TestGitSource_Fetch_ClonesLocalRepo(t *testing.T) {
	t.Parallel()

	// Given
	repoDir, headHash := createTestGitRepo(t, map[string]string{
		"README.md": "hello world",
	})
	dstDir := t.TempDir()
	cloneDir := filepath.Join(dstDir, "clone")
	src := &GitSource{}

	// When
	loc := ParseURI("git+file://" + repoDir).Locator
	if err := src.Fetch(context.Background(), loc, cloneDir); err != nil {
		t.Fatalf("expected clone to succeed, got %v", err)
	}

	// Then
	if _, err := os.Stat(filepath.Join(cloneDir, "README.md")); err != nil {
		t.Fatalf("expected README.md in clone, got %v", err)
	}

	repo, err := git.PlainOpen(cloneDir)
	if err != nil {
		t.Fatalf("expected valid git repo at clone dir, got %v", err)
	}
	head, err := repo.Head()
	if err != nil {
		t.Fatalf("expected HEAD reference, got %v", err)
	}
	if head.Hash().String() != headHash {
		t.Fatalf("expected HEAD %s, got %s", headHash, head.Hash().String())
	}
}

func TestGitSource_Fetch_BranchRef(t *testing.T) {
	t.Parallel()

	// Given
	repoDir, _ := createTestGitRepo(t, map[string]string{"main.txt": "on main"})
	addBranchToTestRepo(t, repoDir, "feature", "feature.txt", "on feature")
	dstDir := t.TempDir()
	cloneDir := filepath.Join(dstDir, "clone")
	src := &GitSource{}

	// When
	err := src.Fetch(context.Background(), ParseURI(repoDir+"@feature").Locator, cloneDir)
	if err != nil {
		t.Fatalf("expected branch clone to succeed, got %v", err)
	}

	// Then
	if _, err := os.Stat(filepath.Join(cloneDir, "feature.txt")); err != nil {
		t.Fatalf("expected feature.txt from branch, got %v", err)
	}
}

func TestGitSource_Fetch_TagRef(t *testing.T) {
	t.Parallel()

	// Given
	repoDir, _ := createTestGitRepo(t, map[string]string{"release.txt": "v1.0.0"})
	tagHash := addTagToTestRepo(t, repoDir, "v1.0.0")
	addCommitToTestRepo(t, repoDir, "after-tag.txt", "after tag")
	dstDir := t.TempDir()
	cloneDir := filepath.Join(dstDir, "clone")
	src := &GitSource{}

	// When
	err := src.Fetch(context.Background(), ParseURI(repoDir+"@v1.0.0").Locator, cloneDir)
	if err != nil {
		t.Fatalf("expected tag clone to succeed, got %v", err)
	}

	// Then
	if _, err := os.Stat(filepath.Join(cloneDir, "release.txt")); err != nil {
		t.Fatalf("expected release.txt from tag, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(cloneDir, "after-tag.txt")); err == nil {
		t.Fatal("expected after-tag.txt to not be present at tag checkout")
	}

	repo, err := git.PlainOpen(cloneDir)
	if err != nil {
		t.Fatalf("expected valid repo: %v", err)
	}
	head, err := repo.Head()
	if err != nil {
		t.Fatalf("expected HEAD: %v", err)
	}
	if head.Hash().String() != tagHash {
		t.Fatalf("expected tag commit %s, got %s", tagHash, head.Hash().String())
	}
}

func TestGitSource_Probe_NoRef(t *testing.T) {
	t.Parallel()

	// Given
	repoDir, headHash := createTestGitRepo(t, map[string]string{"file.txt": "content"})
	src := &GitSource{}

	// When
	probe, err := src.Probe(context.Background(), ParseURI(repoDir).Locator)
	hash := probe.Identity
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Then
	if hash != gitIdentity(headHash) {
		t.Fatalf("expected %s, got %s", headHash, hash)
	}
}

func TestGitSource_Probe_BranchRef(t *testing.T) {
	t.Parallel()

	// Given
	repoDir, _ := createTestGitRepo(t, map[string]string{"main.txt": "main"})
	addBranchToTestRepo(t, repoDir, "feature", "feature.txt", "feature")

	repo, err := git.PlainOpen(repoDir)
	if err != nil {
		t.Fatalf("open repo: %v", err)
	}
	featureRef, err := repo.Reference(plumbing.NewBranchReferenceName("feature"), true)
	if err != nil {
		t.Fatalf("get feature ref: %v", err)
	}
	wantHash := featureRef.Hash().String()

	src := &GitSource{}

	// When
	probe, err := src.Probe(context.Background(), ParseURI(repoDir+"@feature").Locator)
	hash := probe.Identity
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Then
	if hash != gitIdentity(wantHash) {
		t.Fatalf("expected %s, got %s", wantHash, hash)
	}
}

func TestGitSource_Fetch_CommitSHA(t *testing.T) {
	t.Parallel()

	// Given
	repoDir, headHash := createTestGitRepo(t, map[string]string{
		"pinned.txt": "pinned content",
	})
	addCommitToTestRepo(t, repoDir, "newer.txt", "newer content")

	dstDir := t.TempDir()
	cloneDir := filepath.Join(dstDir, "clone")
	src := &GitSource{}

	// When
	err := src.Fetch(context.Background(), ParseURI(repoDir+"@"+headHash).Locator, cloneDir)
	if err != nil {
		t.Fatalf("expected SHA clone to succeed, got %v", err)
	}

	// Then
	if _, err := os.Stat(filepath.Join(cloneDir, "pinned.txt")); err != nil {
		t.Fatalf("expected pinned.txt in clone, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(cloneDir, "newer.txt")); err == nil {
		t.Fatal("expected newer.txt to not be present at pinned commit")
	}

	repo, err := git.PlainOpen(cloneDir)
	if err != nil {
		t.Fatalf("expected valid repo: %v", err)
	}
	head, err := repo.Head()
	if err != nil {
		t.Fatalf("expected HEAD: %v", err)
	}
	if head.Hash().String() != headHash {
		t.Fatalf("expected HEAD %s, got %s", headHash, head.Hash().String())
	}
}

//nolint:nonamedreturns
func createTestGitRepo(t *testing.T, files map[string]string) (repoPath, headHash string) {
	t.Helper()

	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatalf("git init: %v", err)
	}

	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatalf("worktree: %v", err)
	}

	for name, content := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), dirPerm); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte(content), filePerm); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if _, err := worktree.Add(name); err != nil {
			t.Fatalf("git add %s: %v", name, err)
		}
	}

	hash, err := worktree.Commit("initial commit", &git.CommitOptions{
		Author: &object.Signature{Name: "Test", Email: "test@test.com", When: time.Unix(1, 0)},
	})
	if err != nil {
		t.Fatalf("commit: %v", err)
	}

	return dir, hash.String()
}

func addCommitToTestRepo(t *testing.T, repoPath, fileName, content string) {
	t.Helper()

	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		t.Fatalf("open repo: %v", err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatalf("worktree: %v", err)
	}

	full := filepath.Join(repoPath, fileName)
	if err := os.WriteFile(full, []byte(content), filePerm); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := worktree.Add(fileName); err != nil {
		t.Fatalf("git add: %v", err)
	}
	if _, err := worktree.Commit("add "+fileName, &git.CommitOptions{
		Author: &object.Signature{Name: "Test", Email: "test@test.com", When: time.Unix(2, 0)},
	}); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

func addBranchToTestRepo(t *testing.T, repoPath, branchName, fileName, content string) {
	t.Helper()

	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		t.Fatalf("open repo: %v", err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		t.Fatalf("worktree: %v", err)
	}

	if err := worktree.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName(branchName),
		Create: true,
	}); err != nil {
		t.Fatalf("checkout branch: %v", err)
	}

	full := filepath.Join(repoPath, fileName)
	if err := os.WriteFile(full, []byte(content), filePerm); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := worktree.Add(fileName); err != nil {
		t.Fatalf("git add: %v", err)
	}
	if _, err := worktree.Commit("add "+fileName, &git.CommitOptions{
		Author: &object.Signature{Name: "Test", Email: "test@test.com", When: time.Unix(3, 0)},
	}); err != nil {
		t.Fatalf("commit: %v", err)
	}

	if err := worktree.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName("master"),
	}); err != nil {
		if err := worktree.Checkout(&git.CheckoutOptions{
			Branch: plumbing.NewBranchReferenceName("main"),
		}); err != nil {
			t.Fatalf("checkout back to default: %v", err)
		}
	}
}

func addTagToTestRepo(t *testing.T, repoPath, tagName string) string {
	t.Helper()

	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		t.Fatalf("open repo: %v", err)
	}
	head, err := repo.Head()
	if err != nil {
		t.Fatalf("head: %v", err)
	}
	tagRef := plumbing.NewTagReferenceName(tagName)
	if err := repo.Storer.SetReference(plumbing.NewHashReference(tagRef, head.Hash())); err != nil {
		t.Fatalf("set tag: %v", err)
	}

	return head.Hash().String()
}

func TestGitSource_Probe_CommitSHANeedsNoRemote(t *testing.T) {
	t.Parallel()

	// Given
	src := &GitSource{}
	const sha = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"

	// When
	probe, err := src.Probe(
		context.Background(),
		Locator{URL: "https://unreachable.invalid/org/repo.git", Ref: sha},
	)
	if err != nil {
		t.Fatalf("expected no remote access, got %v", err)
	}

	// Then
	if probe.Identity != gitIdentity(sha) {
		t.Fatalf("identity = %q, want %q", probe.Identity, gitIdentity(sha))
	}
}

func TestGitSource_Probe_UnreachableRemoteIsReported(t *testing.T) {
	t.Parallel()

	// Given
	src := &GitSource{}

	// When
	_, err := src.Probe(
		context.Background(),
		Locator{URL: "https://unreachable.invalid/org/repo.git", Ref: "main"},
	)

	// Then
	if err == nil {
		t.Fatal("expected an error for an unreachable remote")
	}
}
