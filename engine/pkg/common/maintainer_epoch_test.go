// Copyright 2026 PingCAP, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// See the License for the specific language governing permissions and
// limitations under the License.

package common

import (
	"testing"

	cerror "github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestMaintainerEpochMatches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		reported uint64
		current  uint64
		expected bool
	}{
		{name: "both zero", reported: 0, current: 0, expected: true},
		{name: "reported zero", reported: 0, current: 5, expected: true},
		{name: "current zero", reported: 5, current: 0, expected: true},
		{name: "equal", reported: 5, current: 5, expected: true},
		{name: "stale", reported: 4, current: 5, expected: false},
		{name: "ahead", reported: 6, current: 5, expected: false},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, MaintainerEpochMatches(tt.reported, tt.current))
		})
	}
}

func TestAdvanceChangefeedEpoch(t *testing.T) {
	t.Parallel()

	// Candidate is ahead, so it is used directly.
	got, err := AdvanceChangefeedEpoch(10, 5)
	require.NoError(t, err)
	require.Equal(t, uint64(10), got)

	// Candidate is behind, so current+1 is used.
	got, err = AdvanceChangefeedEpoch(3, 5)
	require.NoError(t, err)
	require.Equal(t, uint64(6), got)

	// Candidate equals current.
	got, err = AdvanceChangefeedEpoch(5, 5)
	require.NoError(t, err)
	require.Equal(t, uint64(6), got)

	// Overflow is rejected.
	_, err = AdvanceChangefeedEpoch(0, ^uint64(0))
	require.Error(t, err)
	require.True(t, cerror.ErrSchedulerRequestFailed.Equal(err))
}
