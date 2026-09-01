// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package resource

import (
	"net/url"
	"path/filepath"
	"strings"
)

type Locator struct {
	URL string
	Ref string
}

func (l Locator) Scheme() string {
	idx := strings.Index(l.URL, "://")
	if idx < 0 {
		return ""
	}

	return l.URL[:idx]
}

func (l Locator) String() string {
	if strings.TrimSpace(l.Ref) == "" {
		return l.URL
	}

	return l.URL + "@" + l.Ref
}

type Descriptor struct {
	Locator      Locator
	Sha256       string
	Extract      bool
	Subpath      string
	DownloadPath string
}

func ParseURI(uri string) Descriptor {
	rest, subpath := splitSubpath(uri)
	rawURL, ref := splitGitRef(rest)

	return Descriptor{
		Locator: Locator{URL: rawURL, Ref: ref},
		Subpath: subpath,
	}
}

func splitGitRef(rawURL string) (location, ref string) { //nolint:nonamedreturns
	location, ref = splitRef(rawURL)
	if ref == "" || (!IsGitSourceURL(location) && !isLocalGitWorktree(location)) {
		return rawURL, ""
	}

	return location, ref
}

func splitSubpath(uri string) (rest, subpath string) { //nolint:nonamedreturns
	rest, rawSubpath, found := strings.CutLast(uri, "#")
	if !found {
		return uri, ""
	}
	decoded, err := url.PathUnescape(rawSubpath)
	if err != nil {
		return rest, rawSubpath
	}

	return rest, decoded
}

// An @ in an SCP-style Git URL before the colon, or in a URL's authority,
// belongs to the user name.
func splitRef(rawURL string) (location, ref string) { //nolint:nonamedreturns
	location, ref, found := strings.CutLast(rawURL, "@")
	if !found {
		return rawURL, ""
	}
	if strings.HasPrefix(rawURL, "git@") && !strings.Contains(location, ":") {
		return rawURL, ""
	}
	if _, rest, ok := strings.Cut(location, "://"); ok && !strings.Contains(rest, "/") {
		return rawURL, ""
	}
	// A container image reference names its content with a digest after an @,
	// which belongs to the reference rather than being a ref suffix.
	if strings.HasPrefix(ref, "sha256:") {
		return rawURL, ""
	}

	return location, ref
}

// ResolveLocalLocation resolves a relative local location against dir. The
// scheme is kept as written: a plain path to a git working tree with a ref
// resolves through git, and file:// would hand it to the file source.
func ResolveLocalLocation(dir, location string) string {
	path, hasScheme := strings.CutPrefix(location, FileURLScheme)
	if filepath.IsAbs(path) {
		return location
	}
	if hasScheme {
		return FileURLScheme + filepath.Join(dir, path)
	}

	return filepath.Join(dir, path)
}
