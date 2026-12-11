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
	"testing"

	cerrors "github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestDataKeyIDToString(t *testing.T) {
	t.Parallel()

	id := DataKeyID{'a', 'b', 'c'}
	require.Equal(t, "abc", id.ToString())
}

func TestDataKeyIDFromString(t *testing.T) {
	t.Parallel()

	id, err := DataKeyIDFromString("abc")
	require.NoError(t, err)
	require.Equal(t, DataKeyID{'a', 'b', 'c'}, id)
	require.Equal(t, "abc", id.ToString())

	_, err = DataKeyIDFromString("ab")
	require.Error(t, err)
	require.True(t, cerrors.ErrInvalidDataKeyID.Equal(err))

	_, err = DataKeyIDFromString("abcd")
	require.Error(t, err)
	require.True(t, cerrors.ErrInvalidDataKeyID.Equal(err))
}
