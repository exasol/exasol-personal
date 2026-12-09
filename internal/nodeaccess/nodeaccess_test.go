// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package nodeaccess

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"github.com/exasol/exasol-personal/internal/remote"
	"github.com/exasol/exasol-personal/internal/resource"
	"golang.org/x/crypto/ssh"
)

// helperArg makes the test binary print its remaining arguments, so it can
// stand in for the executable of command access.
const helperArg = "nodeaccess-helper"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == helperArg {
		_, _ = os.Stdout.WriteString(strings.Join(os.Args[2:], " "))
		os.Exit(0)
	}

	m.Run()
}

func commandNode(access config.NodeAccess) config.DeploymentNode {
	access.Kind = KindCommand
	access.Exec = []string{helperArg, "exec"}

	return config.DeploymentNode{Access: &access}
}

func runOnNode(ctx context.Context, t *testing.T, node config.DeploymentNode) (string, error) {
	t.Helper()

	transport, err := Open(config.NewDeploymentDir(t.TempDir()), "n11", node)
	if err != nil {
		return "", err
	}
	var output bytes.Buffer
	err = transport.Run(ctx, []string{"uname", "-a"}, false, Stdio{Out: &output, Err: &output})

	return output.String(), err
}

func TestCommandAccessRunsExecutableWithCommand(t *testing.T) {
	t.Parallel()

	// Given
	node := commandNode(config.NodeAccess{Executable: os.Args[0]})

	// When
	output, err := runOnNode(t.Context(), t, node)
	// Then
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if output != "exec uname -a" {
		t.Fatalf("output = %q, want the exec arguments followed by the command", output)
	}
}

func TestCommandAccessResolvesResourceAgainAfterCacheIsCleared(t *testing.T) {
	t.Parallel()

	// Given
	cacheRoot := t.TempDir()
	resolver, err := resource.New(resource.Options{
		Definitions: resource.ResourceSpec{"node-tool": {Artifact: map[string]resource.ArtifactSpec{
			"any": {URL: "file://" + os.Args[0]},
		}}},
		CacheRoot: cacheRoot,
		Platform:  resource.Platform{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH},
	})
	if err != nil {
		t.Fatalf("build resolver: %v", err)
	}
	ctx := resource.NewContext(t.Context(), resolver)
	node := commandNode(config.NodeAccess{Resource: "node-tool"})
	if _, err := runOnNode(ctx, t, node); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if err := os.RemoveAll(cacheRoot); err != nil {
		t.Fatalf("clear cache: %v", err)
	}

	// When
	output, err := runOnNode(ctx, t, node)
	// Then
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if output != "exec uname -a" {
		t.Fatalf("output = %q, want the resolved executable's output", output)
	}
}

func TestSSHAccessConnectsWithLauncherClient(t *testing.T) {
	t.Parallel()

	// Given
	deployment := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatalf("encode key: %v", err)
	}
	keyFile := filepath.Join(deployment, "node_access.pem")
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	_ = listener.Close()
	node := config.DeploymentNode{PublicIp: "127.0.0.1", Access: &config.NodeAccess{
		Kind: KindSSH, User: "exasol", Port: port, KeyFile: "node_access.pem",
	}}
	transport, err := Open(config.NewDeploymentDir(deployment), "n11", node)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	// When
	err = transport.Run(t.Context(), []string{"true"}, false, Stdio{})

	// Then
	if !errors.Is(err, remote.ErrFailedToConnect) {
		t.Fatalf("error = %v, want the SSH client's connection failure", err)
	}
}

func TestOpenRejectsUnknownKind(t *testing.T) {
	t.Parallel()

	// Given
	node := config.DeploymentNode{Access: &config.NodeAccess{Kind: "telnet"}}

	// When
	_, err := Open(config.NewDeploymentDir(t.TempDir()), "n11", node)

	// Then
	if !errors.Is(err, ErrUnknownKind) || !strings.Contains(err.Error(), `"telnet"`) {
		t.Fatalf("error = %v, want one naming the kind", err)
	}
}

func TestOpenRejectsNodeWithoutAccess(t *testing.T) {
	t.Parallel()

	// When
	_, err := Open(config.NewDeploymentDir(t.TempDir()), "n11", config.DeploymentNode{})

	// Then
	if !errors.Is(err, ErrNoAccess) || err.Error() != `node "n11" has no shell access` {
		t.Fatalf("error = %v, want one naming the node", err)
	}
}
