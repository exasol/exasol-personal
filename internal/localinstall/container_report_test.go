// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package localinstall

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestContainerReportDescribesTheContainersFate(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		state    string
		expected ContainerReport
		crashed  bool
	}{
		"serving": {
			state: "true 0 0\n", expected: ContainerReport{Running: true},
		},
		"exited": {
			state: "false 137 0\n", expected: ContainerReport{ExitCode: 137}, crashed: true,
		},
		"up between two crashes": {
			state:    "true 0 12\n",
			expected: ContainerReport{Running: true, Restarts: 12}, crashed: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given
			runner := &scriptedRunner{replies: []scriptedReply{
				{prefix: "podman container inspect", output: test.state},
				{prefix: "podman logs --tail 50 db", output: "out\n", stderr: "err\n"},
			}}
			test.expected.Output = "out\nerr"

			// When
			report, err := newPodmanRuntime(runner).Report(context.Background(), "db", 50)

			// Then
			require.NoError(t, err)
			require.Equal(t, test.expected, *report)
			require.Equal(t, test.crashed, report.Crashed())
		})
	}
}

func TestContainerReportFailsForAMissingContainer(t *testing.T) {
	t.Parallel()

	// Given
	missing := errors.New("no such container")
	runner := &scriptedRunner{replies: []scriptedReply{
		{prefix: "podman container inspect", err: missing},
	}}

	// When
	_, err := newPodmanRuntime(runner).Report(context.Background(), "db", 50)

	// Then
	require.ErrorIs(t, err, missing)
}
