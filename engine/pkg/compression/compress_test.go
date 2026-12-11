// Copyright 2023 PingCAP, Inc.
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

package compression

import (
	"bytes"
	"testing"

	"github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestSupported(t *testing.T) {
	t.Parallel()

	tests := []struct {
		codec    string
		expected bool
	}{
		{None, true},
		{Snappy, true},
		{LZ4, true},
		{"", false},
		{"gzip", false},
		{"Snappy", false}, // case sensitive
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.codec, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, Supported(tt.codec))
		})
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	t.Parallel()

	payloads := [][]byte{
		{},
		[]byte("a"),
		[]byte("hello world"),
		bytes.Repeat([]byte("tibridge-compression-test-"), 1024),
	}
	codecs := []string{None, Snappy, LZ4}
	for _, codec := range codecs {
		codec := codec
		for _, payload := range payloads {
			payload := payload
			encoded, err := Encode(codec, payload)
			require.NoError(t, err)
			if codec == None {
				require.Equal(t, payload, encoded)
			}

			decoded, err := Decode(codec, encoded)
			require.NoError(t, err)
			require.True(t, bytes.Equal(payload, decoded))
		}
	}
}

func TestEncodeDecodeNil(t *testing.T) {
	t.Parallel()

	for _, codec := range []string{None, Snappy, LZ4} {
		codec := codec
		encoded, err := Encode(codec, nil)
		require.NoError(t, err)
		decoded, err := Decode(codec, encoded)
		require.NoError(t, err)
		require.Empty(t, decoded)
	}
}

func TestEncodeUnsupported(t *testing.T) {
	t.Parallel()

	_, err := Encode("gzip", []byte("data"))
	require.Error(t, err)
	require.True(t, errors.ErrCompressionFailed.Equal(err))
}

func TestDecodeUnsupported(t *testing.T) {
	t.Parallel()

	_, err := Decode("gzip", []byte("data"))
	require.Error(t, err)
	require.True(t, errors.ErrCompressionFailed.Equal(err))
}

func TestDecodeInvalidSnappy(t *testing.T) {
	t.Parallel()

	_, err := Decode(Snappy, []byte("not a valid snappy stream"))
	require.Error(t, err)
}

func TestDecodeInvalidLZ4(t *testing.T) {
	t.Parallel()

	_, err := Decode(LZ4, []byte("not a valid lz4 stream"))
	require.Error(t, err)
}
