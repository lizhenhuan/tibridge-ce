// Copyright 2021 PingCAP, Inc.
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

package integrity

import (
	"testing"

	"github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func strPtr(s string) *string {
	return &s
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		checkLevel    *string
		handleLevel   *string
		expectErr     bool
		expectEnabled bool
		expectHandle  bool
	}{
		{
			name:      "both nil is invalid",
			expectErr: true,
		},
		{
			name:        "none and warn",
			checkLevel:  strPtr(CheckLevelNone),
			handleLevel: strPtr(CorruptionHandleLevelWarn),
			expectErr:   false,
		},
		{
			name:          "correctness and error",
			checkLevel:    strPtr(CheckLevelCorrectness),
			handleLevel:   strPtr(CorruptionHandleLevelError),
			expectErr:     false,
			expectEnabled: true,
			expectHandle:  true,
		},
		{
			name:       "invalid check level",
			checkLevel: strPtr("invalid"),
			expectErr:  true,
		},
		{
			name:        "invalid handle level",
			handleLevel: strPtr("panic"),
			expectErr:   true,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := &Config{
				IntegrityCheckLevel:   tt.checkLevel,
				CorruptionHandleLevel: tt.handleLevel,
			}
			err := cfg.Validate()
			if tt.expectErr {
				require.Error(t, err)
				require.True(t, errors.ErrInvalidReplicaConfig.Equal(err))
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.expectEnabled, cfg.Enabled())
			require.Equal(t, tt.expectHandle, cfg.ErrorHandle())
		})
	}
}

func TestConfigEnabled(t *testing.T) {
	t.Parallel()

	require.False(t, (&Config{}).Enabled())
	require.False(t, (&Config{IntegrityCheckLevel: strPtr(CheckLevelNone)}).Enabled())
	require.True(t, (&Config{IntegrityCheckLevel: strPtr(CheckLevelCorrectness)}).Enabled())
}

func TestConfigErrorHandle(t *testing.T) {
	t.Parallel()

	require.False(t, (&Config{}).ErrorHandle())
	require.False(t, (&Config{CorruptionHandleLevel: strPtr(CorruptionHandleLevelWarn)}).ErrorHandle())
	require.True(t, (&Config{CorruptionHandleLevel: strPtr(CorruptionHandleLevelError)}).ErrorHandle())
}
