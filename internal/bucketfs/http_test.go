// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	testRead  = Credential{Username: "r", Password: "read-secret"}
	testWrite = Credential{Username: "w", Password: "write-secret"}
)

// fakeBucketFS imitates the BucketFS HTTP service for one bucket.
type fakeBucketFS struct {
	mu       sync.Mutex
	files    map[string][]byte
	requests []string
}

func (fake *fakeBucketFS) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.requests = append(fake.requests, request.Method+" "+request.URL.EscapedPath())

	path, found := strings.CutPrefix(request.URL.Path, "/default/")
	if !found {
		writer.WriteHeader(http.StatusBadRequest)

		return
	}
	user, password, _ := request.BasicAuth()
	isWriter := user == testWrite.Username && password == testWrite.Password
	isReader := isWriter || (user == testRead.Username && password == testRead.Password)

	switch {
	case request.Method == http.MethodGet && !isReader:
		writer.WriteHeader(http.StatusUnauthorized)
	case request.Method == http.MethodGet:
		fake.serveGet(writer, path)
	case request.Method != http.MethodPut && request.Method != http.MethodDelete:
		writer.WriteHeader(http.StatusMethodNotAllowed)
	case !isWriter:
		writer.WriteHeader(http.StatusForbidden)
	case request.Method == http.MethodPut:
		content, _ := io.ReadAll(request.Body)
		fake.files[path] = content
	default:
		fake.serveDelete(writer, path)
	}
}

func (fake *fakeBucketFS) serveGet(writer http.ResponseWriter, path string) {
	if path == "" {
		for name := range fake.files {
			_, _ = io.WriteString(writer, name+"\n")
		}

		return
	}
	content, ok := fake.files[path]
	if !ok {
		writer.WriteHeader(http.StatusNotFound)

		return
	}
	_, _ = writer.Write(content)
}

func (fake *fakeBucketFS) serveDelete(writer http.ResponseWriter, path string) {
	if _, ok := fake.files[path]; !ok {
		writer.WriteHeader(http.StatusNotFound)

		return
	}
	delete(fake.files, path)
}

func newFakeServer(t *testing.T) (*fakeBucketFS, HTTPConfig) {
	t.Helper()

	fake := &fakeBucketFS{files: map[string][]byte{}}
	server := httptest.NewTLSServer(fake)
	t.Cleanup(server.Close)

	host, portText, err := net.SplitHostPort(server.Listener.Addr().String())
	require.NoError(t, err)
	port, err := strconv.Atoi(portText)
	require.NoError(t, err)
	sum := sha256.Sum256(server.Certificate().Raw)

	return fake, HTTPConfig{
		Host:            host,
		Port:            port,
		Bucket:          DefaultBucketID(),
		Read:            testRead,
		Write:           testWrite,
		CertFingerprint: strings.ToUpper(hex.EncodeToString(sum[:])),
	}
}

func TestHTTPBackendRoundTrip(t *testing.T) {
	t.Parallel()

	// Given
	fake, config := newFakeServer(t)
	backend, err := NewHTTPBackend(config)
	require.NoError(t, err)
	ctx := context.Background()

	// When files are uploaded
	put(t, backend, "vs/a b 100%.jar", "jar")
	put(t, backend, "c.txt", "c")

	// Then they are listed sorted and downloadable
	paths, err := backend.List(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"c.txt", "vs/a b 100%.jar"}, paths)
	var content bytes.Buffer
	require.NoError(t, backend.Get(ctx, "vs/a b 100%.jar", &content))
	assert.Equal(t, "jar", content.String())

	// When a file is deleted
	require.NoError(t, backend.Delete(ctx, "c.txt"))

	// Then it is gone
	paths, err = backend.List(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"vs/a b 100%.jar"}, paths)
	assert.Contains(t, fake.requests, "PUT /default/vs/a%20b%20100%25.jar")
}

func TestHTTPBackendListsNamesWithSurroundingWhitespace(t *testing.T) {
	t.Parallel()

	// Given
	_, config := newFakeServer(t)
	backend, err := NewHTTPBackend(config)
	require.NoError(t, err)
	put(t, backend, " spaced.txt ", "s")

	// When
	paths, err := backend.List(context.Background())

	// Then the listed name can be downloaded
	require.NoError(t, err)
	assert.Equal(t, []string{" spaced.txt "}, paths)
	var content bytes.Buffer
	require.NoError(t, backend.Get(context.Background(), paths[0], &content))
	assert.Equal(t, "s", content.String())
}

func TestHTTPBackendUsesTheReadCredentialForReadsAndWriteCredentialForChanges(
	t *testing.T,
) {
	t.Parallel()

	// Given a backend whose write credential is the read credential
	_, config := newFakeServer(t)
	config.Write = testRead
	backend, err := NewHTTPBackend(config)
	require.NoError(t, err)

	// When
	_, listErr := backend.List(context.Background())
	putErr := backend.Put(context.Background(), "a.txt", strings.NewReader("a"), 1)

	// Then reads succeed and writes are rejected
	require.NoError(t, listErr)
	require.ErrorIs(t, putErr, ErrCredentialsRejected)
	assert.NotContains(t, putErr.Error(), testRead.Password)
}

func TestHTTPBackendReportsMissingFiles(t *testing.T) {
	t.Parallel()

	// Given
	_, config := newFakeServer(t)
	backend, err := NewHTTPBackend(config)
	require.NoError(t, err)

	// When
	getErr := backend.Get(context.Background(), "missing.txt", io.Discard)
	deleteErr := backend.Delete(context.Background(), "missing.txt")

	// Then
	require.ErrorIs(t, getErr, ErrNotFound)
	require.ErrorIs(t, deleteErr, ErrNotFound)
}

func TestHTTPBackendRejectsAnUnexpectedCertificate(t *testing.T) {
	t.Parallel()

	// Given a backend expecting a different certificate
	fake, config := newFakeServer(t)
	config.CertFingerprint = strings.Repeat("AB", sha256.Size)
	backend, err := NewHTTPBackend(config)
	require.NoError(t, err)

	// When
	putErr := backend.Put(context.Background(), "a.txt", strings.NewReader("a"), 1)

	// Then nothing is transferred
	require.ErrorIs(t, putErr, ErrCertificateMismatch)
	assert.Empty(t, fake.requests)
}

func TestHTTPBackendAcceptsColonSeparatedFingerprints(t *testing.T) {
	t.Parallel()

	// Given
	_, config := newFakeServer(t)
	pairs := []string{}
	for index := 0; index < len(config.CertFingerprint); index += 2 {
		pairs = append(pairs, config.CertFingerprint[index:index+2])
	}
	config.CertFingerprint = strings.Join(pairs, ":")
	backend, err := NewHTTPBackend(config)
	require.NoError(t, err)

	// When
	_, listErr := backend.List(context.Background())

	// Then
	require.NoError(t, listErr)
}

func TestNewHTTPBackendRequiresAFingerprint(t *testing.T) {
	t.Parallel()

	// When
	_, err := NewHTTPBackend(HTTPConfig{Host: "example", Port: 2581, Bucket: DefaultBucketID()})

	// Then
	require.Error(t, err)
}
