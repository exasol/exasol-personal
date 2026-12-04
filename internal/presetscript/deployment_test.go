// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presetscript

import (
	"bytes"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/exasol/exasol-personal/internal/config"
	"go.starlark.net/starlark"
)

type presetFile struct{ name, content string }

func withPresetFile(name, content string) presetFile {
	return presetFile{name, content}
}

// runDeploymentScript runs deploy(ctx) of a script against the deployment in
// dir, and returns what the script stored with record().
func runDeploymentScript(
	t *testing.T, dir string, output io.Writer, script string, files ...presetFile,
) ([]string, error) {
	t.Helper()

	rec := &recorder{}
	launcher := rec.module()
	maps.Copy(launcher, Launcher(Env{Output: output, Deployment: config.NewDeploymentDir(dir)}))
	preset := writePreset(t, "a", `load("@launcher", "record", "run", "deployment", "node", "log")
`+script)
	for _, file := range files {
		writeFile(t, filepath.Join(preset.Dir, file.name), file.content)
	}
	value := starlark.NewDict(1)
	if err := value.SetKey(starlark.String("helper"), starlark.String(os.Args[0])); err != nil {
		t.Fatalf("build ctx: %v", err)
	}

	err := New([]Preset{preset}, launcher).Call(t.Context(), "a", "deploy", value)

	return rec.calls, err
}

func TestSetNodeWritesDeploymentInfo(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	_, err := runDeploymentScript(t, dir, nil, `
def deploy(ctx):
    deployment.set_node("n11", publicIp = "10.0.0.1", database = {"dbPort": "8563"})
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	info, err := config.ReadDeploymentInfo(config.NewDeploymentDir(dir))
	if err != nil {
		t.Fatalf("read deployment info: %v", err)
	}
	if info.Connection == nil || info.Connection.Host != "10.0.0.1" ||
		info.Connection.DBPort != 8563 {
		t.Fatalf("connection = %+v, want the node's endpoint", info.Connection)
	}
}

func TestNodeReadsNodeAfterUpdate(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	calls, err := runDeploymentScript(t, dir, nil, `
def deploy(ctx):
    deployment.set_node("n11", publicIp = "10.0.0.1")
    deployment.set_node("n11", privateIp = "192.168.0.1")
    node = deployment.node("n11")
    record(node["publicIp"], node["privateIp"], *deployment.nodes().keys())
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !slices.Equal(calls, []string{"10.0.0.1", "192.168.0.1", "n11"}) {
		t.Fatalf("calls = %q, want both updates of n11", calls)
	}
}

func TestSetNodeRejectsDatabasePortWithoutHost(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	_, err := runDeploymentScript(t, dir, nil, `
def deploy(ctx):
    deployment.set_node("n11", database = {"dbPort": "8563"})
`)

	// Then
	if err == nil || !strings.Contains(err.Error(), `node "n11": database.dbPort needs a host`) {
		t.Fatalf("error = %v, want one naming the node and the missing host", err)
	}
}

func TestSetNodeRejectsUnknownField(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	_, err := runDeploymentScript(t, dir, nil, `
def deploy(ctx):
    deployment.set_node("n11", hostname = "node-1")
`)

	// Then
	if err == nil || !strings.Contains(err.Error(), `unknown field "hostname"`) {
		t.Fatalf("error = %v, want one naming the unknown field", err)
	}
}

func TestSetCommandPublishesCommandForNode(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	_, err := runDeploymentScript(t, dir, nil, `
def deploy(ctx):
    deployment.set_node("n11", access = {"kind": "command", "executable": "docker"})
    deployment.set_command("container", "n11", ["c4", "connect"], tty = True)
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	info, err := config.ReadDeploymentInfo(config.NewDeploymentDir(dir))
	if err != nil {
		t.Fatalf("read deployment info: %v", err)
	}
	command := info.Commands["container"]
	if command.Node != "n11" || !slices.Equal(command.Argv, []string{"c4", "connect"}) ||
		!command.Tty {
		t.Fatalf("container command = %+v, want the published command", command)
	}
}

func TestSecretsReadsSecretsAfterUpdate(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()

	// When
	calls, err := runDeploymentScript(t, dir, nil, `
def deploy(ctx):
    deployment.set_secrets(dbPassword = "db-secret")
    deployment.set_secrets(adminUiPassword = "ui-secret")
    secrets = deployment.secrets()
    record(secrets["dbPassword"], secrets["adminUiPassword"])
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !slices.Equal(calls, []string{"db-secret", "ui-secret"}) {
		t.Fatalf("calls = %q, want both secrets", calls)
	}
}

func TestSecretsAreMaskedInCommandOutput(t *testing.T) {
	t.Parallel()

	// Given
	dir := t.TempDir()
	if err := config.WriteSecrets(dir, &config.Secrets{DbPassword: "db-secret"}); err != nil {
		t.Fatalf("write secrets: %v", err)
	}
	var output bytes.Buffer

	// When
	_, err := runDeploymentScript(t, dir, &output, `
def deploy(ctx):
    password = deployment.secrets()["dbPassword"]
    run([ctx["helper"], "password=" + password], env = {"`+helperEnv+`": "args"})
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got := output.String(); got != "password=***" {
		t.Fatalf("output = %q, want the secret masked", got)
	}
}

//nolint:paralleltest // Replaces the process-wide default logger.
func TestSecretsAreMaskedInPrint(t *testing.T) {
	// Given
	logs := captureLogs(t)
	dir := t.TempDir()

	// When
	_, err := runDeploymentScript(t, dir, nil, `
def deploy(ctx):
    deployment.set_secrets(dbPassword = "db-secret")
    print("password:", deployment.secrets()["dbPassword"])
`)
	// Then
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got := logs.messages(slog.LevelInfo); !slices.Equal(got, []string{"password: ***"}) {
		t.Fatalf("logs = %q, want the secret masked", got)
	}
}
