// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package bucketfs

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DefaultServicePort is the HTTPS port of the default BucketFS service on cloud deployments.
const DefaultServicePort = 2581

const (
	httpDialTimeout           = 30 * time.Second
	httpResponseHeaderTimeout = 5 * time.Minute
)

var (
	ErrCertificateMismatch = errors.New(
		"the BucketFS service presented a certificate that does not match the deployment",
	)
	ErrCredentialsRejected = errors.New("BucketFS rejected the stored credentials")
)

type Credential struct {
	Username string
	Password string
}

// HTTPConfig describes how to reach one bucket through the BucketFS HTTPS service.
type HTTPConfig struct {
	Host   string
	Port   int
	Bucket Bucket
	Read   Credential
	Write  Credential
	// CertFingerprint is the hex SHA-256 of the expected server certificate.
	CertFingerprint    string
	InsecureSkipVerify bool
}

// HTTPBackend accesses a bucket through the BucketFS HTTPS service.
type HTTPBackend struct {
	baseURL *url.URL
	bucket  Bucket
	read    Credential
	write   Credential
	client  *http.Client
}

var _ Backend = (*HTTPBackend)(nil)

func NewHTTPBackend(config HTTPConfig) (*HTTPBackend, error) {
	expected := normalizeFingerprint(config.CertFingerprint)
	if expected == "" && !config.InsecureSkipVerify {
		return nil, errors.New(
			"the deployment has no recorded certificate to verify the BucketFS service",
		)
	}

	// The certificate names no DNS or IP address, so it is pinned by fingerprint
	// in VerifyConnection instead of verified against a host name. Go cannot
	// skip only the host name check.
	tlsConfig := &tls.Config{ // NOSONAR: verified by fingerprint pinning
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec
		VerifyConnection: func(state tls.ConnectionState) error {
			if config.InsecureSkipVerify {
				return nil
			}

			return verifyFingerprint(state, expected)
		},
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: httpDialTimeout}).DialContext,
		TLSClientConfig:       tlsConfig,
		TLSHandshakeTimeout:   httpDialTimeout,
		ResponseHeaderTimeout: httpResponseHeaderTimeout,
	}

	return &HTTPBackend{
		baseURL: &url.URL{
			Scheme: "https",
			Host:   net.JoinHostPort(config.Host, strconv.Itoa(config.Port)),
			Path:   "/" + config.Bucket.Name + "/",
		},
		bucket: config.Bucket,
		read:   config.Read,
		write:  config.Write,
		client: &http.Client{Transport: transport},
	}, nil
}

func (backend *HTTPBackend) List(ctx context.Context) ([]string, error) {
	response, err := backend.do(ctx, http.MethodGet, "", backend.read, nil, 0)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if err := backend.checkStatus(response, ""); err != nil {
		return nil, err
	}

	paths := []string{}
	scanner := bufio.NewScanner(response.Body)
	for scanner.Scan() {
		if line := strings.TrimSpace(scanner.Text()); line != "" {
			paths = append(paths, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	slices.Sort(paths)

	return paths, nil
}

func (backend *HTTPBackend) Put(
	ctx context.Context,
	path string,
	content io.Reader,
	size int64,
) error {
	response, err := backend.do(ctx, http.MethodPut, path, backend.write, content, size)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	return backend.checkStatus(response, path)
}

func (backend *HTTPBackend) Get(ctx context.Context, path string, dest io.Writer) error {
	response, err := backend.do(ctx, http.MethodGet, path, backend.read, nil, 0)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if err := backend.checkStatus(response, path); err != nil {
		return err
	}

	_, err = io.Copy(dest, response.Body)

	return err
}

func (backend *HTTPBackend) Delete(ctx context.Context, path string) error {
	response, err := backend.do(ctx, http.MethodDelete, path, backend.write, nil, 0)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	return backend.checkStatus(response, path)
}

func (backend *HTTPBackend) do(
	ctx context.Context,
	method, path string,
	credential Credential,
	body io.Reader,
	size int64,
) (*http.Response, error) {
	target := backend.baseURL.JoinPath(strings.Split(path, "/")...)
	if path == "" {
		target = backend.baseURL
	}

	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.ContentLength = size
	}
	request.SetBasicAuth(credential.Username, credential.Password)

	slog.Debug("BucketFS request", "method", method, "bucket", backend.bucket.String(),
		"path", path)

	response, err := backend.client.Do(request)
	if err != nil {
		if errors.Is(err, ErrCertificateMismatch) {
			return nil, ErrCertificateMismatch
		}

		return nil, fmt.Errorf("cannot reach the BucketFS service at %s: %w",
			backend.baseURL.Host, unwrapURLError(err))
	}

	return response, nil
}

func (backend *HTTPBackend) checkStatus(response *http.Response, path string) error {
	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		return nil
	case response.StatusCode == http.StatusNotFound && path != "":
		return fmt.Errorf("%w: %s", ErrNotFound, path)
	case response.StatusCode == http.StatusUnauthorized,
		response.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w for bucket %s", ErrCredentialsRejected, backend.bucket)
	default:
		return fmt.Errorf("BucketFS request for bucket %s failed: %s",
			backend.bucket, response.Status)
	}
}

func verifyFingerprint(state tls.ConnectionState, expected string) error {
	if len(state.PeerCertificates) == 0 {
		return ErrCertificateMismatch
	}

	sum := sha256.Sum256(state.PeerCertificates[0].Raw)
	if hex.EncodeToString(sum[:]) != expected {
		return ErrCertificateMismatch
	}

	return nil
}

func normalizeFingerprint(fingerprint string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(fingerprint), ":", ""))
}

func unwrapURLError(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return urlErr.Err
	}

	return err
}
