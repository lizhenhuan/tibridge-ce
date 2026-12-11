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
	"testing"

	"github.com/pingcap/ticdc/heartbeatpb"
	"github.com/stretchr/testify/require"
)

func span(tableID int64, start, end string) *heartbeatpb.TableSpan {
	return &heartbeatpb.TableSpan{TableID: tableID, StartKey: []byte(start), EndKey: []byte(end)}
}

func TestNewDataRange(t *testing.T) {
	t.Parallel()

	s := span(1, "a", "b")
	dr := NewDataRange(7, s, 100, 200)
	require.Equal(t, uint64(7), dr.ClusterID)
	require.Same(t, s, dr.Span)
	require.Equal(t, uint64(100), dr.GetStartTs())
	require.Equal(t, uint64(200), dr.GetEndTs())
	require.Contains(t, dr.String(), "startTs: 100")
}

func TestDataRangeEqual(t *testing.T) {
	t.Parallel()

	a := NewDataRange(1, span(1, "a", "b"), 100, 200)
	b := NewDataRange(1, span(1, "a", "b"), 100, 200)
	require.True(t, a.Equal(b))

	b.CommitTsStart = 101
	require.False(t, a.Equal(b))

	b = NewDataRange(1, span(1, "a", "b"), 100, 201)
	require.False(t, a.Equal(b))

	b = NewDataRange(1, span(2, "a", "b"), 100, 200)
	require.False(t, a.Equal(b))
}

func TestDataRangeMerge(t *testing.T) {
	t.Parallel()

	a := NewDataRange(1, span(1, "a", "b"), 100, 200)
	require.Same(t, a, a.Merge(nil))

	// Different spans cannot be merged.
	require.Nil(t, a.Merge(NewDataRange(1, span(2, "a", "b"), 100, 200)))

	// Merging extends the range to cover both.
	merged := a.Merge(NewDataRange(1, span(1, "a", "b"), 50, 300))
	require.Same(t, a, merged)
	require.Equal(t, uint64(50), merged.CommitTsStart)
	require.Equal(t, uint64(300), merged.CommitTsEnd)

	// Merging with a contained range does not shrink.
	merged = a.Merge(NewDataRange(1, span(1, "a", "b"), 60, 250))
	require.Equal(t, uint64(50), merged.CommitTsStart)
	require.Equal(t, uint64(300), merged.CommitTsEnd)
}

func TestIsTableSpanConsecutive(t *testing.T) {
	t.Parallel()

	prev := span(1, "a", "b")
	cur := span(1, "b", "c")
	require.True(t, IsTableSpanConsecutive(prev, cur))

	// Different table ID.
	require.False(t, IsTableSpanConsecutive(prev, span(2, "b", "c")))

	// Non-adjacent keys.
	require.False(t, IsTableSpanConsecutive(prev, span(1, "c", "d")))
}

func TestLessTableSpan(t *testing.T) {
	t.Parallel()

	require.True(t, LessTableSpan(span(1, "a", "b"), span(1, "c", "d")))
	require.False(t, LessTableSpan(span(1, "c", "d"), span(1, "a", "b")))
}

func TestKeyspaceDDLSpan(t *testing.T) {
	t.Parallel()

	ddlSpan := KeyspaceDDLSpan(0)
	require.Equal(t, DDLSpanTableID, ddlSpan.TableID)
	require.Equal(t, uint32(0), ddlSpan.KeyspaceID)
}
