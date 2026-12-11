// Copyright 2025 PingCAP, Inc.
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

package clock

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMonotonicTimeSub(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		a        MonotonicTime
		b        MonotonicTime
		expected time.Duration
	}{
		{name: "positive", a: MonotonicTime(10 * time.Second), b: MonotonicTime(4 * time.Second), expected: 6 * time.Second},
		{name: "zero", a: MonotonicTime(5 * time.Second), b: MonotonicTime(5 * time.Second), expected: 0},
		{name: "negative", a: MonotonicTime(time.Second), b: MonotonicTime(3 * time.Second), expected: -2 * time.Second},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, tt.a.Sub(tt.b))
		})
	}
}

func TestToMono(t *testing.T) {
	t.Parallel()

	require.Equal(t, MonotonicTime(0), ToMono(unixEpoch))
	require.Equal(t, MonotonicTime(3*time.Second), ToMono(unixEpoch.Add(3*time.Second)))
	// A time before the unix epoch yields a negative duration.
	require.Equal(t, MonotonicTime(-time.Second), ToMono(unixEpoch.Add(-time.Second)))
}

func TestNewClockIsMonotonic(t *testing.T) {
	t.Parallel()

	clk := New()
	first := clk.Mono()
	second := clk.Mono()
	// The real monotonic clock should never move backwards.
	require.GreaterOrEqual(t, second, first)
}

func TestMockClock(t *testing.T) {
	t.Parallel()

	mock := NewMock()
	// A freshly created mock starts at the unix epoch.
	require.Equal(t, MonotonicTime(0), mock.Mono())

	mock.Add(5 * time.Second)
	require.Equal(t, MonotonicTime(5*time.Second), mock.Mono())

	mock.Add(-2 * time.Second)
	require.Equal(t, MonotonicTime(3*time.Second), mock.Mono())
}

func TestMonoNow(t *testing.T) {
	t.Parallel()

	before := MonoNow()
	require.Greater(t, before, MonotonicTime(0))
	require.LessOrEqual(t, before, MonoNow())
}
