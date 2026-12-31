// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBucketfsRetryCommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		windows bool
		args    []string
		want    string
	}{
		{
			name: "POSIX shell quotes an apostrophe and inserts the flag before the separator",
			args: []string{"files", "upload", "--", "my dir/user's.zip"},
			want: `exasol files upload --auto-approve -- 'my dir/user'\''s.zip'`,
		},
		{
			name:    "Windows prints both commands for paths with spaces",
			windows: true,
			args: []string{
				"files", "upload", "--deployment-dir", `C:\My deployment\`, `C:\My data\user's.zip`,
			},
			want: `PowerShell: exasol files upload --deployment-dir 'C:\My deployment\' ` +
				`'C:\My data\user''s.zip' --auto-approve` + "\n  " +
				`Command Prompt (cmd.exe): exasol files upload --deployment-dir ` +
				`"C:\My deployment\\" "C:\My data\user's.zip" --auto-approve`,
		},
		{
			name:    "Windows avoids cmd variable expansion",
			windows: true,
			args:    []string{"files", "rm", "reports %old%.zip"},
			want: `PowerShell: exasol files rm 'reports %old%.zip' --auto-approve` + "\n  " +
				"Command Prompt (cmd.exe): rerun the original command " +
				"with --auto-approve before any -- separator.",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, test.want, bucketfsRetryCommand(test.args, test.windows))
		})
	}
}
