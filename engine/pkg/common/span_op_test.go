// Copyright 2024 PingCAP, Inc.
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
	"bytes"
	"testing"

	"github.com/pingcap/ticdc/heartbeatpb"
	"github.com/stretchr/testify/require"
)

func TestStartCompare(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		lhs      []byte
		rhs      []byte
		expected int
	}{
		{name: "both nil", lhs: nil, rhs: nil, expected: 0},
		{name: "both empty", lhs: []byte{}, rhs: []byte{}, expected: 0},
		{name: "lhs nil is negative infinity", lhs: nil, rhs: []byte("a"), expected: -1},
		{name: "rhs nil is negative infinity", lhs: []byte("a"), rhs: nil, expected: 1},
		{name: "lhs less", lhs: []byte("a"), rhs: []byte("b"), expected: -1},
		{name: "lhs greater", lhs: []byte("b"), rhs: []byte("a"), expected: 1},
		{name: "equal", lhs: []byte("a"), rhs: []byte("a"), expected: 0},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, StartCompare(tt.lhs, tt.rhs))
		})
	}
}

func TestEndCompare(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		lhs      []byte
		rhs      []byte
		expected int
	}{
		{name: "both nil", lhs: nil, rhs: nil, expected: 0},
		{name: "lhs nil is positive infinity", lhs: nil, rhs: []byte("a"), expected: 1},
		{name: "rhs nil is positive infinity", lhs: []byte("a"), rhs: nil, expected: -1},
		{name: "lhs less", lhs: []byte("a"), rhs: []byte("b"), expected: -1},
		{name: "lhs greater", lhs: []byte("b"), rhs: []byte("a"), expected: 1},
		{name: "equal", lhs: []byte("a"), rhs: []byte("a"), expected: 0},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, EndCompare(tt.lhs, tt.rhs))
		})
	}
}

func TestIsEmptySpan(t *testing.T) {
	t.Parallel()

	require.True(t, IsEmptySpan(heartbeatpb.TableSpan{}))
	require.False(t, IsEmptySpan(heartbeatpb.TableSpan{StartKey: []byte("a")}))
	require.False(t, IsEmptySpan(heartbeatpb.TableSpan{EndKey: []byte("b")}))
}

func TestHackTableSpan(t *testing.T) {
	t.Parallel()

	span := HackTableSpan(heartbeatpb.TableSpan{})
	require.NotNil(t, span.StartKey)
	require.Empty(t, span.StartKey)
	require.Equal(t, UpperBoundKey, span.EndKey)

	original := heartbeatpb.TableSpan{StartKey: []byte("a"), EndKey: []byte("b")}
	require.Equal(t, original, HackTableSpan(original))
}

func TestGetIntersectSpan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		lhs      heartbeatpb.TableSpan
		rhs      heartbeatpb.TableSpan
		expected heartbeatpb.TableSpan
	}{
		{
			name:     "overlap",
			lhs:      heartbeatpb.TableSpan{StartKey: []byte("a"), EndKey: []byte("e")},
			rhs:      heartbeatpb.TableSpan{StartKey: []byte("c"), EndKey: []byte("g")},
			expected: heartbeatpb.TableSpan{StartKey: []byte("c"), EndKey: []byte("e")},
		},
		{
			name:     "contained",
			lhs:      heartbeatpb.TableSpan{StartKey: []byte("a"), EndKey: []byte("z")},
			rhs:      heartbeatpb.TableSpan{StartKey: []byte("c"), EndKey: []byte("e")},
			expected: heartbeatpb.TableSpan{StartKey: []byte("c"), EndKey: []byte("e")},
		},
		{
			name:     "disjoint",
			lhs:      heartbeatpb.TableSpan{StartKey: []byte("a"), EndKey: []byte("b")},
			rhs:      heartbeatpb.TableSpan{StartKey: []byte("c"), EndKey: []byte("d")},
			expected: heartbeatpb.TableSpan{},
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, GetIntersectSpan(tt.lhs, tt.rhs))
		})
	}
}

func TestIsSubSpan(t *testing.T) {
	t.Parallel()

	parent := heartbeatpb.TableSpan{StartKey: []byte("a"), EndKey: []byte("z")}
	child := heartbeatpb.TableSpan{StartKey: []byte("c"), EndKey: []byte("e")}
	require.True(t, IsSubSpan(child, parent))
	require.False(t, IsSubSpan(parent, child))

	other := heartbeatpb.TableSpan{StartKey: []byte("x"), EndKey: []byte("zz")}
	notSub := heartbeatpb.TableSpan{StartKey: []byte("a"), EndKey: []byte("zz")}
	require.False(t, IsSubSpan(notSub, parent, other))
}

func TestToComparableKey(t *testing.T) {
	t.Parallel()

	// Both nil and empty slices encode to the same memcomparable key.
	require.Equal(t, ToComparableKey([]byte{}), ToComparableKey(nil))

	comparable := ToComparableKey([]byte("abc"))
	require.NotEmpty(t, comparable)
	// Comparable encoding must preserve ordering.
	require.True(t, bytes.Compare(ToComparableKey([]byte("a")), ToComparableKey([]byte("b"))) < 0)
	require.True(t, bytes.Compare(ToComparableKey([]byte("abc")), ToComparableKey([]byte("abd"))) < 0)
}
