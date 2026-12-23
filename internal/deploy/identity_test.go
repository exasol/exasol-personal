// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package deploy

import (
	"regexp"
	"testing"
)

func TestGenerateDatabasePassword_FormatAndUniqueness(t *testing.T) {
	t.Parallel()

	// Given
	pattern := regexp.MustCompile(`^[A-Za-z0-9]{16}$`)
	seen := map[string]bool{}

	for range 100 {
		// When
		password, err := generateDatabasePassword()
		// Then
		if err != nil {
			t.Fatalf("generateDatabasePassword failed: %v", err)
		}
		if !pattern.MatchString(password) {
			t.Fatalf("unexpected database password format %q", password)
		}
		if seen[password] {
			t.Fatalf("generated duplicate database password %q", password)
		}
		seen[password] = true
	}
}

func TestGenerateDeploymentId_Format(t *testing.T) {
	t.Parallel()

	deploymentId, err := GenerateDeploymentId()
	if err != nil {
		t.Fatalf("GenerateDeploymentId failed: %v", err)
	}

	// Note: hex strings can be digits-only (e.g. "24245818") and still be valid.
	pattern := regexp.MustCompile(`^[0-9a-f]{8}$`)
	if !pattern.MatchString(deploymentId) {
		t.Fatalf("unexpected deployment id %q", deploymentId)
	}
}

func TestComputeClusterIdentity_KeyValuePairsWithMachineIDFirst(t *testing.T) {
	t.Parallel()

	// Given
	machineID := "0b5f3a2e6c1d4e8f9a7b2c3d4e5f6a7b"

	// When
	identity := ComputeClusterIdentity(
		machineID, "1a2b3c4d", PresetRef{Name: "aws"}, PresetRef{Name: "ubuntu"},
	)

	// Then
	want := "machineId=" + machineID +
		";product=exasol-personal;deploymentId=1a2b3c4d;infra=aws;install=ubuntu"
	if identity != want {
		t.Fatalf("expected identity %q, got %q", want, identity)
	}
}

func TestComputeClusterIdentity_OmitsMissingMachineID(t *testing.T) {
	t.Parallel()

	// When
	identity := ComputeClusterIdentity(
		" ", "1a2b3c4d", PresetRef{Name: "aws"}, PresetRef{Name: "ubuntu"},
	)

	// Then
	want := "product=exasol-personal;deploymentId=1a2b3c4d;infra=aws;install=ubuntu"
	if identity != want {
		t.Fatalf("expected identity %q, got %q", want, identity)
	}
}

func TestComputeClusterIdentity_SanitisesValues(t *testing.T) {
	t.Parallel()

	// When
	identity := ComputeClusterIdentity(
		"", "", PresetRef{Path: "/presets/my infra;a=b"}, PresetRef{Name: ""},
	)

	// Then
	want := "product=exasol-personal;deploymentId=unknown;infra=my_infra_a_b;install=unknown"
	if identity != want {
		t.Fatalf("expected identity %q, got %q", want, identity)
	}
}

func TestUpgradeClusterIdentity(t *testing.T) {
	t.Parallel()

	const machineID = "0b5f3a2e6c1d4e8f9a7b2c3d4e5f6a7b"
	const current = "product=exasol-personal;deploymentId=1a2b3c4d;infra=aws;install=ubuntu"
	for name, testCase := range map[string]struct {
		identity  string
		machineID string
		want      string
	}{
		"legacy identity": {
			identity:  "exasol-personal;1a2b3c4d;aws;ubuntu",
			machineID: machineID,
			want:      "machineId=" + machineID + ";" + current,
		},
		"legacy identity without machine id": {
			identity: "exasol-personal;1a2b3c4d;aws;ubuntu",
			want:     current,
		},
		"legacy identity with equals sign": {
			identity:  "exasol-personal;1a2b3c4d;my=infra;ubuntu",
			machineID: machineID,
			want: "machineId=" + machineID +
				";product=exasol-personal;deploymentId=1a2b3c4d;infra=my_infra;install=ubuntu",
		},
		"key=value identity without machine id": {
			identity:  current,
			machineID: machineID,
			want:      "machineId=" + machineID + ";" + current,
		},
		"key=value identity with machine id": {
			identity:  "machineId=" + machineID + ";" + current,
			machineID: "ffffffffffffffffffffffffffffffff",
			want:      "machineId=" + machineID + ";" + current,
		},
		"unknown identity": {
			identity:  "custom",
			machineID: machineID,
			want:      "custom",
		},
		"empty identity": {
			machineID: machineID,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// When
			got := upgradeClusterIdentity(testCase.identity, func() string {
				return testCase.machineID
			})

			// Then
			if got != testCase.want {
				t.Fatalf("expected identity %q, got %q", testCase.want, got)
			}
		})
	}
}
