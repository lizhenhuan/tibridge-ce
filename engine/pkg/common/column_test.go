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

package common

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestColumnValueString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		value    interface{}
		expected string
	}{
		{name: "bool true", value: true, expected: "1"},
		{name: "bool false", value: false, expected: "0"},
		{name: "int", value: int(-12), expected: "-12"},
		{name: "int8", value: int8(8), expected: "8"},
		{name: "int16", value: int16(16), expected: "16"},
		{name: "int32", value: int32(32), expected: "32"},
		{name: "int64", value: int64(64), expected: "64"},
		{name: "uint8", value: uint8(8), expected: "8"},
		{name: "uint16", value: uint16(16), expected: "16"},
		{name: "uint32", value: uint32(32), expected: "32"},
		{name: "uint64", value: uint64(64), expected: "64"},
		{name: "float32", value: float32(1.5), expected: "1.5"},
		{name: "float64", value: float64(2.25), expected: "2.25"},
		{name: "string", value: "hello", expected: "hello"},
		{name: "bytes", value: []byte("bytes"), expected: "bytes"},
		{name: "fallback", value: struct{ A int }{A: 1}, expected: "{1}"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, ColumnValueString(tt.value))
		})
	}
}

func TestColumnValueStringNilPanics(t *testing.T) {
	t.Parallel()

	require.Panics(t, func() {
		_ = ColumnValueString(nil)
	})
}

func TestColumnFlagOperations(t *testing.T) {
	t.Parallel()

	var flag ColumnFlagType

	flag.SetIsBinary()
	require.True(t, flag.IsBinary())
	flag.UnsetIsBinary()
	require.False(t, flag.IsBinary())

	flag.SetIsHandleKey()
	require.True(t, flag.IsHandleKey())
	flag.UnsetIsHandleKey()
	require.False(t, flag.IsHandleKey())

	flag.SetIsGeneratedColumn()
	require.True(t, flag.IsGeneratedColumn())
	flag.UnsetIsGeneratedColumn()
	require.False(t, flag.IsGeneratedColumn())

	flag.SetIsPrimaryKey()
	require.True(t, flag.IsPrimaryKey())
	flag.UnsetIsPrimaryKey()
	require.False(t, flag.IsPrimaryKey())

	flag.SetIsUniqueKey()
	require.True(t, flag.IsUniqueKey())
	flag.UnsetIsUniqueKey()
	require.False(t, flag.IsUniqueKey())

	flag.SetIsMultipleKey()
	require.True(t, flag.IsMultipleKey())
	flag.UnsetIsMultipleKey()
	require.False(t, flag.IsMultipleKey())

	flag.SetIsNullable()
	require.True(t, flag.IsNullable())
	flag.UnsetIsNullable()
	require.False(t, flag.IsNullable())

	flag.SetIsUnsigned()
	require.True(t, flag.IsUnsigned())
	flag.UnsetIsUnsigned()
	require.False(t, flag.IsUnsigned())
}

func TestColumnFlagsIndependent(t *testing.T) {
	t.Parallel()

	var flag ColumnFlagType
	flag.SetIsBinary()
	flag.SetIsUnsigned()
	require.True(t, flag.IsBinary())
	require.True(t, flag.IsUnsigned())
	require.False(t, flag.IsPrimaryKey())
}
