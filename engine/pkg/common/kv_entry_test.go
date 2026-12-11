// Copyright 2020 PingCAP, Inc.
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

	"github.com/stretchr/testify/require"
)

func TestRawKVEntryEncodeDecodeRoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		entry *RawKVEntry
	}{
		{
			name: "insert",
			entry: &RawKVEntry{
				OpType:   OpTypePut,
				CRTs:     100,
				StartTs:  99,
				RegionID: 7,
				Key:      []byte("key"),
				Value:    []byte("value"),
				OldValue: nil,
			},
		},
		{
			name: "update",
			entry: &RawKVEntry{
				OpType:   OpTypePut,
				CRTs:     200,
				StartTs:  198,
				RegionID: 8,
				Key:      []byte("k"),
				Value:    []byte("new"),
				OldValue: []byte("old"),
			},
		},
		{
			name: "delete",
			entry: &RawKVEntry{
				OpType:   OpTypeDelete,
				CRTs:     300,
				StartTs:  299,
				RegionID: 9,
				Key:      []byte("gone"),
				Value:    nil,
				OldValue: []byte("prev"),
			},
		},
		{
			name: "resolved",
			entry: &RawKVEntry{
				OpType:  OpTypeResolved,
				CRTs:    400,
				StartTs: 0,
				Key:     []byte{},
			},
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			encoded := tt.entry.Encode()
			require.Len(t, encoded, int(tt.entry.GetSize()))

			var decoded RawKVEntry
			require.NoError(t, decoded.Decode(encoded))
			require.Equal(t, tt.entry.OpType, decoded.OpType)
			require.Equal(t, tt.entry.CRTs, decoded.CRTs)
			require.Equal(t, tt.entry.StartTs, decoded.StartTs)
			require.Equal(t, tt.entry.RegionID, decoded.RegionID)
			require.True(t, bytes.Equal(tt.entry.Key, decoded.Key))
			require.True(t, bytes.Equal(tt.entry.Value, decoded.Value))
			require.True(t, bytes.Equal(tt.entry.OldValue, decoded.OldValue))
		})
	}
}

func TestRawKVEntryEncodeToReusesBuffer(t *testing.T) {
	t.Parallel()

	e := &RawKVEntry{OpType: OpTypePut, Key: []byte("k"), Value: []byte("v")}
	buf := make([]byte, 0, 128)
	out := e.EncodeTo(buf)
	require.Len(t, out, int(e.GetSize()))
}

func TestRawKVEntryDecodeInsufficientHeader(t *testing.T) {
	t.Parallel()

	var e RawKVEntry
	require.Error(t, e.Decode(make([]byte, rawKVEntryHeaderSize-1)))
}

func TestRawKVEntryDecodeInsufficientBody(t *testing.T) {
	t.Parallel()

	src := &RawKVEntry{OpType: OpTypePut, Key: []byte("key"), Value: []byte("value")}
	encoded := src.Encode()
	// Truncating the variable-length part must be detected.
	var e RawKVEntry
	require.Error(t, e.Decode(encoded[:len(encoded)-1]))
}

func TestRawKVEntryTypeHelpers(t *testing.T) {
	t.Parallel()

	insert := &RawKVEntry{OpType: OpTypePut, Value: []byte("v")}
	require.True(t, insert.IsInsert())
	require.False(t, insert.IsUpdate())
	require.Equal(t, "insert", insert.GetType())

	update := &RawKVEntry{OpType: OpTypePut, Value: []byte("v"), OldValue: []byte("o")}
	require.True(t, update.IsUpdate())
	require.False(t, update.IsInsert())
	require.Equal(t, "update", update.GetType())

	del := &RawKVEntry{OpType: OpTypeDelete}
	require.True(t, del.IsDelete())
	require.Equal(t, "delete", del.GetType())

	resolved := &RawKVEntry{OpType: OpTypeResolved}
	require.True(t, resolved.IsResolved())
	require.Equal(t, "resolved", resolved.GetType())

	unknown := &RawKVEntry{OpType: OpTypeUnknown}
	require.Equal(t, "unknown", unknown.GetType())
}

func TestRawKVEntrySplitUpdate(t *testing.T) {
	t.Parallel()

	update := &RawKVEntry{
		OpType:   OpTypePut,
		CRTs:     10,
		StartTs:  9,
		RegionID: 3,
		Key:      []byte("key"),
		Value:    []byte("new"),
		OldValue: []byte("old"),
	}
	del, ins, err := update.SplitUpdate()
	require.NoError(t, err)
	require.NotNil(t, del)
	require.NotNil(t, ins)
	require.Equal(t, OpTypeDelete, del.OpType)
	require.Equal(t, []byte("old"), del.OldValue)
	require.Nil(t, del.Value)
	require.Equal(t, OpTypePut, ins.OpType)
	require.Equal(t, []byte("new"), ins.Value)
	require.Nil(t, ins.OldValue)
	require.Equal(t, update.Key, del.Key)
	require.Equal(t, update.Key, ins.Key)

	// A non-update entry cannot be split.
	insOnly := &RawKVEntry{OpType: OpTypePut, Value: []byte("v")}
	d, i, err := insOnly.SplitUpdate()
	require.NoError(t, err)
	require.Nil(t, d)
	require.Nil(t, i)
}

func TestRawKVEntryGetSize(t *testing.T) {
	t.Parallel()

	e := &RawKVEntry{Key: []byte("abc"), Value: []byte("de"), OldValue: []byte("f")}
	require.Equal(t, int64(rawKVEntryHeaderSize+6), e.GetSize())
}

func TestRawKVEntryString(t *testing.T) {
	t.Parallel()

	e := &RawKVEntry{OpType: OpTypePut, Key: []byte("k"), Value: []byte("v"), StartTs: 1, CRTs: 2, RegionID: 3}
	require.Contains(t, e.String(), "OpType: 1")
	require.Contains(t, e.String(), "Key: k")
}
