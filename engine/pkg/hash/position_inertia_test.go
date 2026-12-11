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

package hash

import (
	"hash/crc32"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPositionInertiaInitialState(t *testing.T) {
	t.Parallel()

	p := NewPositionInertia()
	require.Equal(t, uint32(hashMagicNumber), p.Sum32())
}

func TestPositionInertiaWriteSingle(t *testing.T) {
	t.Parallel()

	p := NewPositionInertia()
	data := []byte("hello, position inertia")
	p.Write(data)

	expected := crc32.ChecksumIEEE(data) ^ uint32(hashMagicNumber)
	require.Equal(t, expected, p.Sum32())
}

func TestPositionInertiaWriteMultipleSlices(t *testing.T) {
	t.Parallel()

	p := NewPositionInertia()
	first := []byte("abc")
	second := []byte("def")
	p.Write(first, second)

	expected := crc32.ChecksumIEEE(append(append([]byte{}, first...), second...))
	require.Equal(t, expected, p.Sum32())
}

func TestPositionInertiaAccumulation(t *testing.T) {
	t.Parallel()

	p := NewPositionInertia()
	a := []byte("first")
	b := []byte("second")
	p.Write(a)
	firstSum := p.Sum32()
	p.Write(b)

	// Each Write XORs the new checksum into the accumulated value, so a
	// second identical write must reset the accumulator back to zero.
	require.Equal(t, firstSum^crc32.ChecksumIEEE(b), p.Sum32())
	p.Write(b)
	require.Equal(t, firstSum, p.Sum32())
}

func TestPositionInertiaReset(t *testing.T) {
	t.Parallel()

	p := NewPositionInertia()
	p.Write([]byte("some data"))
	require.NotEqual(t, uint32(hashMagicNumber), p.Sum32())

	p.Reset()
	require.Equal(t, uint32(hashMagicNumber), p.Sum32())
}

func TestPositionInertiaEmptyWrite(t *testing.T) {
	t.Parallel()

	p := NewPositionInertia()
	// crc32 of nothing is zero, so the accumulator must remain at its
	// initial value.
	p.Write()
	require.Equal(t, uint32(hashMagicNumber), p.Sum32())

	p.Write([]byte{})
	require.Equal(t, uint32(hashMagicNumber), p.Sum32())
}
