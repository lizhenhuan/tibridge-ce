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

package encryption

import (
	"testing"

	cerrors "github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestEncodeDecodeEncryptedDataRoundTrip(t *testing.T) {
	t.Parallel()

	keyID := "abc"
	payload := []byte("secret payload")
	encoded, err := EncodeEncryptedData(payload, 5, keyID)
	require.NoError(t, err)
	require.Len(t, encoded, EncryptionHeaderSize+len(payload))
	require.Equal(t, byte(5), encoded[0])
	require.Equal(t, []byte("abc"), encoded[1:4])

	version, decodedKeyID, data, err := DecodeEncryptedData(encoded)
	require.NoError(t, err)
	require.Equal(t, byte(5), version)
	require.Equal(t, keyID, decodedKeyID)
	require.Equal(t, payload, data)
}

func TestEncodeEncryptedDataErrors(t *testing.T) {
	t.Parallel()

	// data key ID must be exactly 3 bytes.
	_, err := EncodeEncryptedData([]byte("x"), 1, "toolong")
	require.Error(t, err)
	require.True(t, cerrors.ErrInvalidDataKeyID.Equal(err))

	// version 0 is reserved for unencrypted data.
	_, err = EncodeEncryptedData([]byte("x"), VersionUnencrypted, "abc")
	require.Error(t, err)
	require.True(t, cerrors.ErrEncryptionFailed.Equal(err))
}

func TestDecodeEncryptedDataTooShort(t *testing.T) {
	t.Parallel()

	_, _, _, err := DecodeEncryptedData([]byte{1, 2})
	require.Error(t, err)
	require.True(t, cerrors.ErrDecodeFailed.Equal(err))
}

func TestIsEncrypted(t *testing.T) {
	t.Parallel()

	require.False(t, IsEncrypted(nil))
	require.False(t, IsEncrypted([]byte{1, 2, 3}))
	// Zero version means unencrypted.
	require.False(t, IsEncrypted([]byte{0, 1, 2, 3}))
	// Non-zero version but zero data key ID means unencrypted.
	require.False(t, IsEncrypted([]byte{1, 0, 0, 0}))
	// Non-zero version and non-zero key ID means encrypted.
	require.True(t, IsEncrypted([]byte{1, 1, 2, 3}))
}

func TestHasUnencryptedHeader(t *testing.T) {
	t.Parallel()

	require.False(t, HasUnencryptedHeader(nil))
	require.False(t, HasUnencryptedHeader([]byte{1, 2, 3}))
	require.True(t, HasUnencryptedHeader([]byte{0, 0, 0, 0}))
	require.True(t, HasUnencryptedHeader([]byte{0, 0, 0, 0, 1, 2}))
	require.False(t, HasUnencryptedHeader([]byte{1, 0, 0, 0}))
	require.False(t, HasUnencryptedHeader([]byte{0, 1, 0, 0}))
}

func TestIsEncryptedWithVersion(t *testing.T) {
	t.Parallel()

	data := []byte{7, 1, 2, 3, 4}
	require.True(t, IsEncryptedWithVersion(data, 7))
	require.False(t, IsEncryptedWithVersion(data, 8))
	require.False(t, IsEncryptedWithVersion([]byte{7}, 7))
}

func TestGetVersion(t *testing.T) {
	t.Parallel()

	require.Equal(t, byte(0), GetVersion(nil))
	require.Equal(t, byte(7), GetVersion([]byte{7, 1, 2, 3}))
}

func TestEncodeDecodeUnencryptedData(t *testing.T) {
	t.Parallel()

	payload := []byte("plain")
	encoded := EncodeUnencryptedData(payload)
	require.Len(t, encoded, EncryptionHeaderSize+len(payload))
	require.True(t, HasUnencryptedHeader(encoded))

	decoded, err := DecodeUnencryptedData(encoded)
	require.NoError(t, err)
	require.Equal(t, payload, decoded)
}

func TestDecodeUnencryptedDataPanicsOnMissingHeader(t *testing.T) {
	t.Parallel()

	require.Panics(t, func() {
		_, _ = DecodeUnencryptedData([]byte{1, 2, 3})
	})
}

func TestExtractDataKeyID(t *testing.T) {
	t.Parallel()

	keyID, err := ExtractDataKeyID([]byte{1, 'a', 'b', 'c'})
	require.NoError(t, err)
	require.Equal(t, "abc", keyID)

	// Too short.
	_, err = ExtractDataKeyID([]byte{1, 2})
	require.Error(t, err)
	require.True(t, cerrors.ErrDecodeFailed.Equal(err))

	// Not encrypted (version zero).
	_, err = ExtractDataKeyID([]byte{0, 0, 0, 0})
	require.Error(t, err)
	require.True(t, cerrors.ErrDecodeFailed.Equal(err))
}
