// Copyright 2022 PingCAP, Inc.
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

func TestSpanHashMapBasic(t *testing.T) {
	t.Parallel()

	m := NewSpanHashMap[string]()
	require.Equal(t, 0, m.Len())

	s1 := heartbeatpb.TableSpan{TableID: 1, StartKey: []byte("a"), EndKey: []byte("b")}
	s2 := heartbeatpb.TableSpan{TableID: 2, StartKey: []byte("c"), EndKey: []byte("d")}

	require.False(t, m.Has(s1))
	_, ok := m.Get(s1)
	require.False(t, ok)
	require.Empty(t, m.GetV(s1))

	m.ReplaceOrInsert(s1, "v1")
	m.ReplaceOrInsert(s2, "v2")
	require.Equal(t, 2, m.Len())
	require.True(t, m.Has(s1))

	v, ok := m.Get(s1)
	require.True(t, ok)
	require.Equal(t, "v1", v)

	// A span with equal contents (different backing slice) maps to the same item.
	s1Copy := heartbeatpb.TableSpan{TableID: 1, StartKey: []byte("a"), EndKey: []byte("b")}
	require.True(t, m.Has(s1Copy))
	require.Equal(t, "v1", m.GetV(s1Copy))

	// ReplaceOrInsert overwrites.
	m.ReplaceOrInsert(s1, "v1-new")
	require.Equal(t, "v1-new", m.GetV(s1))

	m.Delete(s1)
	require.False(t, m.Has(s1))
	require.Equal(t, 1, m.Len())
}

func TestSpanHashMapRange(t *testing.T) {
	t.Parallel()

	m := NewSpanHashMap[int]()
	m.ReplaceOrInsert(heartbeatpb.TableSpan{TableID: 1}, 1)
	m.ReplaceOrInsert(heartbeatpb.TableSpan{TableID: 2}, 2)
	m.ReplaceOrInsert(heartbeatpb.TableSpan{TableID: 3}, 3)

	seen := make(map[int64]int)
	m.Range(func(span heartbeatpb.TableSpan, value int) bool {
		seen[span.TableID] = value
		return true
	})
	require.Len(t, seen, 3)
	require.Equal(t, 1, seen[1])
	require.Equal(t, 2, seen[2])
	require.Equal(t, 3, seen[3])

	// Returning false stops iteration.
	count := 0
	m.Range(func(span heartbeatpb.TableSpan, value int) bool {
		count++
		return false
	})
	require.Equal(t, 1, count)
}

func TestHashTableSpanInRange(t *testing.T) {
	t.Parallel()

	s := &heartbeatpb.TableSpan{TableID: 1, StartKey: []byte("abc")}
	const slots = 16
	got := HashTableSpan(s, slots)
	require.GreaterOrEqual(t, got, 0)
	require.Less(t, got, slots)

	// Hashing is deterministic.
	require.Equal(t, got, HashTableSpan(s, slots))
}

func TestHashTableSpanEmptyStartKey(t *testing.T) {
	t.Parallel()

	s := &heartbeatpb.TableSpan{TableID: 100}
	got := HashTableSpan(s, 8)
	require.GreaterOrEqual(t, got, 0)
	require.Less(t, got, 8)
}
