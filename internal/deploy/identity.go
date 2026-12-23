// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"crypto/rand"
	"encoding/hex"
	"math/big"
	"path/filepath"
	"strings"
)

const (
	// DeploymentIdPrefix matches the historical prefix used by infrastructure presets.
	clusterIdentityPrefix = "exasol-personal"
	// The alphabet needs no escaping in connection strings, shells, or Nano's
	// password file.
	databasePasswordAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	databasePasswordLength   = 16
)

const (
	machineIDKey               = "machineId="
	productKey                 = "product="
	legacyClusterIdentityParts = 4
)

var identityValueReplacer = strings.NewReplacer(";", "_", "=", "_", " ", "_")

// GenerateDeploymentId creates a short, stable identifier for a deployment.
//
// Design goal: keep it readable and compatible with existing preset conventions.
// The generated ID has the form "exasol-" + 8 lowercase hex characters.
func GenerateDeploymentId() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}

	return hex.EncodeToString(b[:]), nil
}

// generateDatabasePassword returns a uniformly random password drawn from
// databasePasswordAlphabet.
func generateDatabasePassword() (string, error) {
	alphabetSize := big.NewInt(int64(len(databasePasswordAlphabet)))
	password := make([]byte, databasePasswordLength)
	for index := range password {
		position, err := rand.Int(rand.Reader, alphabetSize)
		if err != nil {
			return "", err
		}
		password[index] = databasePasswordAlphabet[position.Int64()]
	}

	return string(password), nil
}

func presetIdentityToken(p PresetRef) string {
	var tok string
	if p.IsPath() {
		tok = filepath.Base(filepath.Clean(strings.TrimSpace(p.Path)))
	} else {
		tok = strings.TrimSpace(p.Name)
	}

	return identityValue(tok)
}

func identityValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "unknown"
	}

	return identityValueReplacer.Replace(value)
}

// ComputeClusterIdentity returns the launcher-governed cluster identity string.
//
// The string is treated as opaque by presets and scripts. The machineId
// pair is left out when machineID is empty.
func ComputeClusterIdentity(
	machineID, deploymentId string,
	infraPreset PresetRef,
	installPreset PresetRef,
) string {
	return formatClusterIdentity(
		machineID,
		deploymentId,
		presetIdentityToken(infraPreset),
		presetIdentityToken(installPreset),
	)
}

func formatClusterIdentity(machineID, deploymentId, infra, install string) string {
	pairs := []string{
		productKey + clusterIdentityPrefix,
		"deploymentId=" + identityValue(deploymentId),
		"infra=" + identityValue(infra),
		"install=" + identityValue(install),
	}
	if machineID = strings.TrimSpace(machineID); machineID != "" {
		pairs = append([]string{machineIDKey + identityValue(machineID)}, pairs...)
	}

	return strings.Join(pairs, ";")
}

// upgradeClusterIdentity returns identity in the key=value format with the
// machine ID first, or identity itself when it already has a
// machine ID or has an unknown format.
func upgradeClusterIdentity(identity string, machineID func() string) string {
	if strings.HasPrefix(identity, machineIDKey) {
		return identity
	}
	if parts := strings.Split(identity, ";"); len(parts) == legacyClusterIdentityParts &&
		parts[0] == clusterIdentityPrefix {
		return formatClusterIdentity(machineID(), parts[1], parts[2], parts[3])
	}
	if strings.HasPrefix(identity, productKey) {
		if id := machineID(); id != "" {
			return machineIDKey + identityValue(id) + ";" + identity
		}
	}

	return identity
}
