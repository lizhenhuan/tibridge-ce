// Copyright 2023 PingCAP, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// See the License for the specific language governing permissions and
// limitations under the License.

package config

import (
	"testing"

	"github.com/pingcap/ticdc/pkg/compression"
	"github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestNewDefaultLargeMessageHandleConfig(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultLargeMessageHandleConfig()
	require.Equal(t, LargeMessageHandleOptionNone, cfg.LargeMessageHandleOption)
	require.Equal(t, compression.None, cfg.LargeMessageHandleCompression)
	require.True(t, cfg.Disabled())
	require.False(t, cfg.EnableClaimCheck())
	require.False(t, cfg.HandleKeyOnly())
}

func TestLargeMessageHandleConfigAdjustAndValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		cfg          *LargeMessageHandleConfig
		protocol     Protocol
		extension    bool
		expectErr    bool
		expectOption string
	}{
		{
			name:         "empty defaults to none",
			cfg:          &LargeMessageHandleConfig{},
			protocol:     ProtocolOpen,
			expectOption: LargeMessageHandleOptionNone,
		},
		{
			name:         "none is always valid",
			cfg:          &LargeMessageHandleConfig{LargeMessageHandleOption: LargeMessageHandleOptionNone},
			protocol:     ProtocolCsv,
			expectOption: LargeMessageHandleOptionNone,
		},
		{
			name:      "unsupported compression",
			cfg:       &LargeMessageHandleConfig{LargeMessageHandleCompression: "gzip"},
			protocol:  ProtocolOpen,
			expectErr: true,
		},
		{
			name:      "unknown option",
			cfg:       &LargeMessageHandleConfig{LargeMessageHandleOption: "unknown"},
			protocol:  ProtocolOpen,
			expectErr: true,
		},
		{
			name:         "claim check with open",
			cfg:          &LargeMessageHandleConfig{LargeMessageHandleOption: LargeMessageHandleOptionClaimCheck, ClaimCheckStorageURI: "s3://bucket"},
			protocol:     ProtocolOpen,
			expectOption: LargeMessageHandleOptionClaimCheck,
		},
		{
			name:      "claim check missing storage uri",
			cfg:       &LargeMessageHandleConfig{LargeMessageHandleOption: LargeMessageHandleOptionClaimCheck},
			protocol:  ProtocolOpen,
			expectErr: true,
		},
		{
			name:      "claim check raw value not supported for open",
			cfg:       &LargeMessageHandleConfig{LargeMessageHandleOption: LargeMessageHandleOptionClaimCheck, ClaimCheckStorageURI: "s3://bucket", ClaimCheckRawValue: true},
			protocol:  ProtocolOpen,
			expectErr: true,
		},
		{
			name:      "canal-json requires extension",
			cfg:       &LargeMessageHandleConfig{LargeMessageHandleOption: LargeMessageHandleOptionHandleKeyOnly},
			protocol:  ProtocolCanalJSON,
			extension: false,
			expectErr: true,
		},
		{
			name:         "canal-json with extension",
			cfg:          &LargeMessageHandleConfig{LargeMessageHandleOption: LargeMessageHandleOptionHandleKeyOnly},
			protocol:     ProtocolCanalJSON,
			extension:    true,
			expectOption: LargeMessageHandleOptionHandleKeyOnly,
		},
		{
			name:      "unsupported protocol",
			cfg:       &LargeMessageHandleConfig{LargeMessageHandleOption: LargeMessageHandleOptionHandleKeyOnly},
			protocol:  ProtocolAvro,
			expectErr: true,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.cfg.AdjustAndValidate(tt.protocol, tt.extension)
			if tt.expectErr {
				require.Error(t, err)
				require.True(t, errors.ErrInvalidReplicaConfig.Equal(err))
				return
			}
			require.NoError(t, err)
			if tt.expectOption != "" {
				require.Equal(t, tt.expectOption, tt.cfg.LargeMessageHandleOption)
			}
			require.Equal(t, compression.None, tt.cfg.LargeMessageHandleCompression)
		})
	}
}

func TestLargeMessageHandleConfigNilReceiver(t *testing.T) {
	t.Parallel()

	var cfg *LargeMessageHandleConfig
	require.False(t, cfg.HandleKeyOnly())
	require.False(t, cfg.EnableClaimCheck())
	require.False(t, cfg.Disabled())
}
