// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseBucketAcceptsServiceAndBucket(t *testing.T) {
	t.Parallel()

	// When
	bucket, err := ParseBucket("bfsdefault/libs")

	// Then
	require.NoError(t, err)
	assert.Equal(t, Bucket{Service: "bfsdefault", Name: "libs"}, bucket)
	assert.Equal(t, "/buckets/bfsdefault/libs/a/b.jar", bucket.InDatabasePath("a/b.jar"))
}

func TestParseBucketRejectsMalformedSelectors(t *testing.T) {
	t.Parallel()

	for _, selector := range []string{
		"", "bfsdefault", "/default", "bfsdefault/", "a/b/c", "../default", "bfs default/x",
		"bfsdefault/..", ".hidden/default",
	} {
		t.Run(selector, func(t *testing.T) {
			t.Parallel()

			// When
			_, err := ParseBucket(selector)

			// Then
			require.ErrorIs(t, err, ErrInvalidBucket)
		})
	}
}

func TestResolvePathAcceptsBucketRelativePaths(t *testing.T) {
	t.Parallel()

	testCases := map[string]string{
		"a.jar":        "a.jar",
		"vs/a.jar":     "vs/a.jar",
		"./vs/a.jar":   "vs/a.jar",
		"x/y/z/.a.txt": "x/y/z/.a.txt",
	}
	for arg, want := range testCases {
		t.Run(arg, func(t *testing.T) {
			t.Parallel()

			// When
			bucket, path, err := ResolvePath(DefaultBucketID(), false, arg)

			// Then
			require.NoError(t, err)
			assert.Equal(t, DefaultBucketID(), bucket)
			assert.Equal(t, want, path)
		})
	}
}

func TestResolvePathRejectsPathsLeavingTheBucket(t *testing.T) {
	t.Parallel()

	for _, arg := range []string{
		"", ".", "..", "../x.jar", "a/../../x.jar", "a//b", "/a.jar", "a/", `a\b.jar`,
		"a/./b", "/buckets/bfsdefault/default/../x",
	} {
		t.Run(arg, func(t *testing.T) {
			t.Parallel()

			// When
			_, _, err := ResolvePath(DefaultBucketID(), false, arg)

			// Then
			require.ErrorIs(t, err, ErrInvalidPath)
		})
	}
}

func TestResolvePathUsesTheBucketOfAnInDatabasePath(t *testing.T) {
	t.Parallel()

	// When
	bucket, path, err := ResolvePath(
		DefaultBucketID(), false, "/buckets/bfsdefault/libs/vs/a.jar",
	)

	// Then
	require.NoError(t, err)
	assert.Equal(t, Bucket{Service: "bfsdefault", Name: "libs"}, bucket)
	assert.Equal(t, "vs/a.jar", path)
}

func TestResolvePathRejectsAnInDatabasePathContradictingTheSelectedBucket(t *testing.T) {
	t.Parallel()

	// Given
	selected := Bucket{Service: "bfsdefault", Name: "other"}

	// When
	_, _, err := ResolvePath(selected, true, "/buckets/bfsdefault/default/a.jar")

	// Then
	require.ErrorIs(t, err, ErrInvalidPath)
	assert.Contains(t, err.Error(), "--bucket selects bfsdefault/other")
}

func TestResolvePathAcceptsAnInDatabasePathMatchingTheSelectedBucket(t *testing.T) {
	t.Parallel()

	// When
	bucket, path, err := ResolvePath(
		DefaultBucketID(), true, "/buckets/bfsdefault/default/a.jar",
	)

	// Then
	require.NoError(t, err)
	assert.Equal(t, DefaultBucketID(), bucket)
	assert.Equal(t, "a.jar", path)
}

func TestResolvePathRejectsIncompleteInDatabasePaths(t *testing.T) {
	t.Parallel()

	for _, arg := range []string{
		"/buckets/", "/buckets/bfsdefault", "/buckets/bfsdefault/default",
	} {
		t.Run(arg, func(t *testing.T) {
			t.Parallel()

			// When
			_, _, err := ResolvePath(DefaultBucketID(), false, arg)

			// Then
			require.ErrorIs(t, err, ErrInvalidPath)
		})
	}
}

func TestCleanPrefixAllowsTheWholeBucketAndDirectories(t *testing.T) {
	t.Parallel()

	testCases := map[string]string{"": "", ".": "", "/": "", "vs": "vs", "vs/": "vs", "a/b/": "a/b"}
	for arg, want := range testCases {
		t.Run(arg, func(t *testing.T) {
			t.Parallel()

			// When
			prefix, err := CleanPrefix(arg)

			// Then
			require.NoError(t, err)
			assert.Equal(t, want, prefix)
		})
	}
}

func TestResolvePrefixAcceptsAWholeBucketInDatabasePath(t *testing.T) {
	t.Parallel()

	testCases := map[string]string{
		"/buckets/bfsdefault/libs":     "",
		"/buckets/bfsdefault/libs/":    "",
		"/buckets/bfsdefault/libs/vs":  "vs",
		"/buckets/bfsdefault/libs/vs/": "vs",
	}
	for arg, want := range testCases {
		t.Run(arg, func(t *testing.T) {
			t.Parallel()

			// When
			bucket, prefix, err := ResolvePrefix(DefaultBucketID(), false, arg)

			// Then
			require.NoError(t, err)
			assert.Equal(t, Bucket{Service: "bfsdefault", Name: "libs"}, bucket)
			assert.Equal(t, want, prefix)
		})
	}
}

func TestResolvePrefixRejectsAServiceWithoutBucket(t *testing.T) {
	t.Parallel()

	// When
	_, _, err := ResolvePrefix(DefaultBucketID(), false, "/buckets/bfsdefault")

	// Then
	require.ErrorIs(t, err, ErrInvalidPath)
}

func TestCleanPrefixRejectsTraversal(t *testing.T) {
	t.Parallel()

	// When
	_, err := CleanPrefix("../")

	// Then
	require.ErrorIs(t, err, ErrInvalidPath)
}

func TestHasPrefixMatchesWholeSegments(t *testing.T) {
	t.Parallel()

	assert.True(t, HasPrefix("vs/a.jar", ""))
	assert.True(t, HasPrefix("vs/a.jar", "vs"))
	assert.True(t, HasPrefix("vs/a.jar", "vs/a.jar"))
	assert.False(t, HasPrefix("vs2/a.jar", "vs"))
	assert.False(t, HasPrefix("vs", "vs/a.jar"))
}

func TestIsSystemPathMatchesDatabaseInstalledFiles(t *testing.T) {
	t.Parallel()

	assert.True(t, IsSystemPath("EXASolution-2026/nschroot"))
	assert.True(t, IsSystemPath("EXASolution-2026"))
	assert.False(t, IsSystemPath("EXASolution/x"))
	assert.False(t, IsSystemPath("lib/EXASolution-2026/x"))
	assert.False(t, IsSystemPath("exasolution-2026/x"))
}
