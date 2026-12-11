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
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestByteArrayUnmarshalJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		input     string
		expected  ByteArray
		expectErr bool
	}{
		{name: "null", input: "null", expected: nil},
		{name: "empty string", input: `""`, expected: ByteArray{}},
		{name: "base64 string", input: `"` + base64.StdEncoding.EncodeToString([]byte{1, 2, 3}) + `"`, expected: ByteArray{1, 2, 3}},
		{name: "int array", input: "[1,2,3]", expected: ByteArray{1, 2, 3}},
		{name: "empty array", input: "[]", expected: ByteArray{}},
		{name: "out of range", input: "[256]", expectErr: true},
		{name: "negative", input: "[-1]", expectErr: true},
		{name: "unsupported type", input: "true", expectErr: true},
		{name: "invalid base64", input: `"not base64!"`, expectErr: true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var b ByteArray
			err := b.UnmarshalJSON([]byte(tt.input))
			if tt.expectErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.expected, b)
		})
	}
}

func TestByteArrayInStruct(t *testing.T) {
	t.Parallel()

	type wrapper struct {
		Data ByteArray `json:"data"`
	}
	var w wrapper
	require.NoError(t, json.Unmarshal([]byte(`{"data":[65,66,67]}`), &w))
	require.Equal(t, ByteArray("ABC"), w.Data)
}
