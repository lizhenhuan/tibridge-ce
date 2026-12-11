// Copyright 2026 PingCAP, Inc.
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
	"bytes"
	"testing"

	cerrors "github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestAES256CTRCipherRoundTrip(t *testing.T) {
	t.Parallel()

	cipher := NewAES256CTRCipher()
	require.Equal(t, 16, cipher.IVSize())

	for _, keySize := range []int{16, 24, 32} {
		key := bytes.Repeat([]byte{0x01}, keySize)
		iv := bytes.Repeat([]byte{0x02}, 16)
		plaintext := []byte("the quick brown fox jumps over the lazy dog")

		ciphertext, err := cipher.Encrypt(plaintext, key, iv)
		require.NoError(t, err)
		require.Len(t, ciphertext, len(plaintext))
		require.NotEqual(t, plaintext, ciphertext)

		decrypted, err := cipher.Decrypt(ciphertext, key, iv)
		require.NoError(t, err)
		require.Equal(t, plaintext, decrypted)
	}
}

func TestAES256CTRCipherEmptyData(t *testing.T) {
	t.Parallel()

	cipher := NewAES256CTRCipher()
	key := bytes.Repeat([]byte{0x01}, 32)
	iv := bytes.Repeat([]byte{0x02}, 16)

	ciphertext, err := cipher.Encrypt(nil, key, iv)
	require.NoError(t, err)
	require.Empty(t, ciphertext)

	decrypted, err := cipher.Decrypt(ciphertext, key, iv)
	require.NoError(t, err)
	require.Empty(t, decrypted)
}

func TestAES256CTRCipherInvalidKeySize(t *testing.T) {
	t.Parallel()

	cipher := NewAES256CTRCipher()
	iv := bytes.Repeat([]byte{0x02}, 16)

	_, err := cipher.Encrypt([]byte("data"), []byte("short"), iv)
	require.Error(t, err)
	require.True(t, cerrors.ErrEncryptionFailed.Equal(err))

	_, err = cipher.Decrypt([]byte("data"), []byte("short"), iv)
	require.Error(t, err)
	require.True(t, cerrors.ErrDecryptionFailed.Equal(err))
}

func TestAES256CTRCipherInvalidIVSize(t *testing.T) {
	t.Parallel()

	cipher := NewAES256CTRCipher()
	key := bytes.Repeat([]byte{0x01}, 32)

	_, err := cipher.Encrypt([]byte("data"), key, []byte("short"))
	require.Error(t, err)
	require.True(t, cerrors.ErrEncryptionFailed.Equal(err))

	_, err = cipher.Decrypt([]byte("data"), key, []byte("short"))
	require.Error(t, err)
	require.True(t, cerrors.ErrDecryptionFailed.Equal(err))
}

func TestGenerateIV(t *testing.T) {
	t.Parallel()

	iv, err := GenerateIV(16)
	require.NoError(t, err)
	require.Len(t, iv, 16)

	// IVs are random, so two calls should usually differ.
	other, err := GenerateIV(16)
	require.NoError(t, err)
	require.NotEqual(t, iv, other)
}
