// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build linux

package nodeaccess

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/exasol/exasol-personal/internal/config"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

// sshServer accepts one session and records the requests the client sends
// on it.
type sshServer struct {
	port     string
	mu       sync.Mutex
	user     string
	requests []string
}

func startSSHServer(t *testing.T, clientKey ssh.PublicKey) *sshServer {
	t.Helper()

	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatalf("host signer: %v", err)
	}
	serverConfig := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if string(key.Marshal()) != string(clientKey.Marshal()) {
				return nil, errors.New("unknown key")
			}

			return &ssh.Permissions{}, nil
		},
	}
	serverConfig.AddHostKey(hostSigner)

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	server := &sshServer{port: port}
	go server.serve(listener, serverConfig)

	return server
}

func (s *sshServer) serve(listener net.Listener, serverConfig *ssh.ServerConfig) {
	conn, err := listener.Accept()
	if err != nil {
		return
	}
	serverConn, channels, requests, err := ssh.NewServerConn(conn, serverConfig)
	if err != nil {
		return
	}
	defer serverConn.Close()
	s.mu.Lock()
	s.user = serverConn.User()
	s.mu.Unlock()
	go ssh.DiscardRequests(requests)

	for newChannel := range channels {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "only sessions")

			continue
		}
		channel, channelRequests, err := newChannel.Accept()
		if err != nil {
			return
		}
		for request := range channelRequests {
			s.mu.Lock()
			s.requests = append(s.requests, request.Type)
			s.mu.Unlock()
			_ = request.Reply(request.Type == "pty-req" || request.Type == "shell", nil)
			if request.Type == "shell" {
				_, _ = channel.SendRequest(
					"exit-status",
					false,
					ssh.Marshal(struct{ Status uint32 }{0}),
				)
				_ = channel.Close()
			}
		}
	}
}

func (s *sshServer) session() (string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.user, slices.Clone(s.requests)
}

// openTerminal returns the terminal side of a new pseudo terminal, so an
// interactive session has a terminal to put into raw mode.
func openTerminal(t *testing.T) *os.File {
	t.Helper()

	controller, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo terminal available: %v", err)
	}
	t.Cleanup(func() { _ = controller.Close() })
	fd := int(controller.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatalf("unlock pseudo terminal: %v", err)
	}
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("pseudo terminal number: %v", err)
	}
	terminal, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open pseudo terminal: %v", err)
	}
	t.Cleanup(func() { _ = terminal.Close() })

	return terminal
}

// The session replaces the process's standard streams with a terminal, so
// the test cannot run in parallel.
//
//nolint:paralleltest
func TestSSHAccessOpensInteractiveSessionWithoutSSHClient(t *testing.T) {
	// Given
	deployment := t.TempDir()
	publicKey, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatalf("encode key: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(deployment, "node_access.pem"), pem.EncodeToMemory(block), 0o600,
	); err != nil {
		t.Fatalf("write key: %v", err)
	}
	clientKey, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatalf("client public key: %v", err)
	}
	server := startSSHServer(t, clientKey)
	t.Setenv("PATH", t.TempDir())
	terminal := openTerminal(t)
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = terminal, terminal
	t.Cleanup(func() { os.Stdin, os.Stdout = stdin, stdout })
	node := config.DeploymentNode{PublicIp: "127.0.0.1", Access: &config.NodeAccess{
		Kind: KindSSH, User: "exasol", Port: server.port, KeyFile: "node_access.pem",
	}}
	transport, err := Open(config.NewDeploymentDir(deployment), "n11", node)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	// When
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	err = transport.Shell(ctx)
	// Then
	if err != nil {
		t.Fatalf("shell: %v", err)
	}
	user, requests := server.session()
	if user != "exasol" || !slices.Contains(requests, "pty-req") ||
		!slices.Contains(requests, "shell") {
		t.Fatalf("session user %q with requests %q, want an interactive shell for exasol",
			user, requests)
	}
}
