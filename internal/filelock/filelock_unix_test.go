// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

//go:build unix

package filelock

import (
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestFlockError_ClassifiesRefusedLocksAsUnsupported(t *testing.T) {
	t.Parallel()

	for _, errno := range []unix.Errno{unix.ENOLCK, unix.EOPNOTSUPP, unix.ENOTSUP} {
		t.Run(errno.Error(), func(t *testing.T) {
			t.Parallel()

			// When
			err := flockError(errno)

			// Then
			require.ErrorIs(t, err, ErrUnsupported)
			require.ErrorIs(t, err, errno)
		})
	}
}

func TestFlockError_KeepsOtherErrorsDistinct(t *testing.T) {
	t.Parallel()

	// When
	err := flockError(unix.EBADF)

	// Then
	require.ErrorIs(t, err, unix.EBADF)
	require.NotErrorIs(t, err, ErrUnsupported)
	require.NotErrorIs(t, err, ErrWouldBlock)
}
