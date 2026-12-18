// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

// Package bucketfs provides file access to the BucketFS buckets of a deployment.
package bucketfs

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	DefaultService = "bfsdefault"
	DefaultBucket  = "default"

	inDatabaseRoot      = "/buckets/"
	inDatabasePathParts = 3
)

var (
	ErrInvalidBucket = errors.New("invalid bucket")
	ErrInvalidPath   = errors.New("invalid bucket path")
	ErrSystemPath    = errors.New("the database manages this path")
)

var (
	namePattern       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	systemPathPattern = regexp.MustCompile(`^EXASolution-[^/]+(/|$)`)
)

// Bucket identifies a bucket of a BucketFS service.
type Bucket struct {
	Service string
	Name    string
}

func DefaultBucketID() Bucket {
	return Bucket{Service: DefaultService, Name: DefaultBucket}
}

func (bucket Bucket) String() string {
	return bucket.Service + "/" + bucket.Name
}

// InDatabasePath returns the path under which SQL and UDFs address a file in the bucket.
func (bucket Bucket) InDatabasePath(path string) string {
	return inDatabaseRoot + bucket.String() + "/" + path
}

// ParseBucket parses a bucket selector of the form <service>/<bucket>.
func ParseBucket(selector string) (Bucket, error) {
	service, name, found := strings.Cut(selector, "/")
	if !found || !validName(service) || !validName(name) {
		return Bucket{}, fmt.Errorf(
			"%w %q: use <service>/<bucket>, for example %s",
			ErrInvalidBucket, selector, DefaultBucketID(),
		)
	}

	return Bucket{Service: service, Name: name}, nil
}

// ResolvePath splits a user-supplied path into its bucket and bucket-relative path.
// A path in the in-database form /buckets/<service>/<bucket>/<path> selects its own
// bucket, which must match the selected bucket when the selection was explicit.
func ResolvePath(selected Bucket, explicit bool, arg string) (Bucket, string, error) {
	bucket, path, err := splitInDatabasePath(selected, explicit, arg)
	if err != nil {
		return Bucket{}, "", err
	}

	cleaned, err := CleanPath(path)
	if err != nil {
		return Bucket{}, "", err
	}

	return bucket, cleaned, nil
}

// ResolvePrefix is ResolvePath for an optional listing prefix, which may also
// name a whole bucket as /buckets/<service>/<bucket>.
func ResolvePrefix(selected Bucket, explicit bool, arg string) (Bucket, string, error) {
	bucket, prefix, err := splitInDatabasePath(selected, explicit, strings.TrimSuffix(arg, "/"))
	if err != nil {
		return Bucket{}, "", err
	}

	cleaned, err := CleanPrefix(prefix)
	if err != nil {
		return Bucket{}, "", err
	}

	return bucket, cleaned, nil
}

func splitInDatabasePath(selected Bucket, explicit bool, arg string) (Bucket, string, error) {
	rest, found := strings.CutPrefix(arg, inDatabaseRoot)
	if !found {
		return selected, arg, nil
	}

	parts := strings.SplitN(rest, "/", inDatabasePathParts)
	if len(parts) < inDatabasePathParts-1 {
		return Bucket{}, "", fmt.Errorf(
			"%w %q: use /buckets/<service>/<bucket>/<path>", ErrInvalidPath, arg,
		)
	}

	parsed, err := ParseBucket(parts[0] + "/" + parts[1])
	if err != nil {
		return Bucket{}, "", err
	}
	if explicit && parsed != selected {
		return Bucket{}, "", fmt.Errorf(
			"%w %q: it belongs to bucket %s, but --bucket selects %s",
			ErrInvalidPath, arg, parsed, selected,
		)
	}

	if len(parts) < inDatabasePathParts {
		return parsed, "", nil
	}

	return parsed, parts[2], nil
}

// CleanPath validates a bucket-relative file path and removes a leading "./".
func CleanPath(path string) (string, error) {
	cleaned := strings.TrimPrefix(path, "./")
	if cleaned == "" || strings.HasPrefix(cleaned, "/") || strings.HasSuffix(cleaned, "/") ||
		strings.Contains(cleaned, `\`) {
		return "", invalidPathError(path)
	}

	for segment := range strings.SplitSeq(cleaned, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", invalidPathError(path)
		}
	}

	return cleaned, nil
}

// CleanPrefix validates an optional listing prefix; an empty prefix selects the whole bucket.
func CleanPrefix(prefix string) (string, error) {
	trimmed := strings.TrimSuffix(prefix, "/")
	if trimmed == "" || trimmed == "." {
		return "", nil
	}

	return CleanPath(trimmed)
}

// HasPrefix reports whether path equals prefix or lies below it.
func HasPrefix(path, prefix string) bool {
	return prefix == "" || path == prefix || strings.HasPrefix(path, prefix+"/")
}

// IsSystemPath reports whether a bucket-relative path belongs to the files the
// database installs into a bucket.
func IsSystemPath(path string) bool {
	return systemPathPattern.MatchString(path)
}

func validName(name string) bool {
	return namePattern.MatchString(name)
}

func invalidPathError(path string) error {
	return fmt.Errorf(
		"%w %q: use a path inside the bucket such as dir/file.jar, "+
			"without empty, '.', or '..' segments",
		ErrInvalidPath, path,
	)
}
