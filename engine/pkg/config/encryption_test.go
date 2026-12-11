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

package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewDefaultEncryptionConfig(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultEncryptionConfig()
	require.False(t, cfg.EnableEncryption)
	require.Equal(t, TomlDuration(time.Hour), cfg.MetaRefreshInterval)
	require.Equal(t, TomlDuration(time.Hour), cfg.MetaCacheTTL)
	require.True(t, cfg.AllowDegradeOnError)
	require.NotNil(t, cfg.KMS)
	require.NotNil(t, cfg.KMS.AWS)
	require.NotNil(t, cfg.KMS.GCP)
}
