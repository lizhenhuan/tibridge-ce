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

package applier

import (
	"testing"

	commonType "github.com/pingcap/ticdc/pkg/common"
	commonEvent "github.com/pingcap/ticdc/pkg/common/event"
	"github.com/pingcap/tidb/pkg/util/chunk"
	"github.com/stretchr/testify/require"
)

func uniqueKeyFlag() uint64 {
	var f commonType.ColumnFlagType
	f.SetIsUniqueKey()
	return uint64(f)
}

func handleKeyFlag() uint64 {
	var f commonType.ColumnFlagType
	f.SetIsHandleKey()
	return uint64(f)
}

func TestColumnValueString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		value    interface{}
		expected string
	}{
		{name: "nil", value: nil, expected: "null"},
		{name: "bool true", value: true, expected: "1"},
		{name: "bool false", value: false, expected: "0"},
		{name: "int", value: int(-1), expected: "-1"},
		{name: "int8", value: int8(8), expected: "8"},
		{name: "int16", value: int16(16), expected: "16"},
		{name: "int32", value: int32(32), expected: "32"},
		{name: "int64", value: int64(64), expected: "64"},
		{name: "uint8", value: uint8(8), expected: "8"},
		{name: "uint16", value: uint16(16), expected: "16"},
		{name: "uint32", value: uint32(32), expected: "32"},
		{name: "uint64", value: uint64(64), expected: "64"},
		{name: "float32", value: float32(1.5), expected: "1.5"},
		{name: "float64", value: float64(2.5), expected: "2.5"},
		{name: "string", value: "abc", expected: "abc"},
		{name: "bytes", value: []byte("xyz"), expected: "xyz"},
		{name: "fallback", value: struct{ A int }{A: 7}, expected: "{7}"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, columnValueString(tt.value))
		})
	}
}

func TestIsNonEmptyUniqueOrHandleCol(t *testing.T) {
	t.Parallel()

	require.True(t, isNonEmptyUniqueOrHandleCol(commonEvent.RedoColumnValue{Flag: uniqueKeyFlag()}))
	require.True(t, isNonEmptyUniqueOrHandleCol(commonEvent.RedoColumnValue{Flag: handleKeyFlag()}))
	require.False(t, isNonEmptyUniqueOrHandleCol(commonEvent.RedoColumnValue{}))

	var primary commonType.ColumnFlagType
	primary.SetIsPrimaryKey()
	require.False(t, isNonEmptyUniqueOrHandleCol(commonEvent.RedoColumnValue{Flag: uint64(primary)}))
}

func TestShouldSplitUpdateEvent(t *testing.T) {
	t.Parallel()

	require.False(t, shouldSplitUpdateEvent(nil))

	// A unique key column changed.
	changed := &commonEvent.RedoDMLEvent{
		Columns:    []commonEvent.RedoColumnValue{{Value: int64(2), Flag: uniqueKeyFlag()}},
		PreColumns: []commonEvent.RedoColumnValue{{Value: int64(1), Flag: uniqueKeyFlag()}},
	}
	require.True(t, shouldSplitUpdateEvent(changed))

	// A unique key column unchanged.
	unchanged := &commonEvent.RedoDMLEvent{
		Columns:    []commonEvent.RedoColumnValue{{Value: int64(1), Flag: uniqueKeyFlag()}},
		PreColumns: []commonEvent.RedoColumnValue{{Value: int64(1), Flag: uniqueKeyFlag()}},
	}
	require.False(t, shouldSplitUpdateEvent(unchanged))

	// A non unique key column changed.
	noKey := &commonEvent.RedoDMLEvent{
		Columns:    []commonEvent.RedoColumnValue{{Value: int64(2)}},
		PreColumns: []commonEvent.RedoColumnValue{{Value: int64(1)}},
	}
	require.False(t, shouldSplitUpdateEvent(noKey))
}

func TestSplitUpdateEvent(t *testing.T) {
	t.Parallel()

	_, _, err := splitUpdateEvent(nil)
	require.Error(t, err)

	update := &commonEvent.RedoDMLEvent{
		Row: &commonEvent.DMLEventInRedoLog{
			StartTs:      10,
			CommitTs:     20,
			Table:        &commonType.TableName{Schema: "db", Table: "tbl"},
			IndexColumns: [][]int{{0}},
		},
		Columns:    []commonEvent.RedoColumnValue{{Value: int64(2)}},
		PreColumns: []commonEvent.RedoColumnValue{{Value: int64(1)}},
	}
	del, ins, err := splitUpdateEvent(update)
	require.NoError(t, err)
	require.NotNil(t, del)
	require.NotNil(t, ins)

	require.Nil(t, del.Row.Columns)
	require.Equal(t, update.PreColumns, del.PreColumns)
	require.Equal(t, update.Row.StartTs, del.Row.StartTs)
	require.Equal(t, update.Row.CommitTs, del.Row.CommitTs)

	require.Nil(t, ins.Row.PreColumns)
	require.Equal(t, update.Columns, ins.Columns)
	require.Equal(t, update.Row.IndexColumns, ins.Row.IndexColumns)
}

func TestEventsGroup(t *testing.T) {
	t.Parallel()

	g := newEventsGroup(42)
	require.Equal(t, int64(42), g.tableID)
	require.Empty(t, g.getEvents())

	e1 := &commonEvent.DMLEvent{CommitTs: 100}
	e2 := &commonEvent.DMLEvent{CommitTs: 200}
	g.append(e1)
	g.append(e2)
	require.Equal(t, uint64(200), g.highWatermark)

	events := g.getEvents()
	require.Len(t, events, 2)
	require.Same(t, e1, events[0])
	require.Same(t, e2, events[1])
	// getEvents resets the internal slice.
	require.Empty(t, g.getEvents())
}

func TestEventsGroupDropsOutOfOrderEvent(t *testing.T) {
	t.Parallel()

	g := newEventsGroup(1)
	g.append(&commonEvent.DMLEvent{CommitTs: 200})
	// A lower commit ts that is not equal to the last one is dropped.
	g.append(&commonEvent.DMLEvent{CommitTs: 100})
	require.Len(t, g.getEvents(), 1)
}

func TestEventsGroupMergesSameCommitTs(t *testing.T) {
	t.Parallel()

	g := newEventsGroup(1)
	g.append(&commonEvent.DMLEvent{CommitTs: 100, Rows: chunk.NewChunkWithCapacity(nil, 0)})
	second := &commonEvent.DMLEvent{CommitTs: 100, Rows: chunk.NewChunkWithCapacity(nil, 0), Length: 5}
	g.append(second)

	events := g.getEvents()
	require.Len(t, events, 1)
	require.Equal(t, int32(5), events[0].Length)
}
