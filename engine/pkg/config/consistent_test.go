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

package config

import (
	"testing"

	"github.com/pingcap/ticdc/pkg/util"
	"github.com/stretchr/testify/require"
)

func TestConsistentConfigDisabled(t *testing.T) {
	t.Parallel()

	require.NoError(t, (&ConsistentConfig{}).ValidateAndAdjust())
	require.NoError(t, (&ConsistentConfig{Level: util.AddressOf("none")}).ValidateAndAdjust())
}

func TestConsistentConfigFlushIntervalTooSmall(t *testing.T) {
	t.Parallel()

	cfg := &ConsistentConfig{
		Level:             util.AddressOf("eventual"),
		FlushIntervalInMs: util.AddressOf(int64(10)),
	}
	require.Error(t, cfg.ValidateAndAdjust())
}

func TestConsistentConfigMetaFlushIntervalTooSmall(t *testing.T) {
	t.Parallel()

	cfg := &ConsistentConfig{
		Level:                 util.AddressOf("eventual"),
		MetaFlushIntervalInMs: util.AddressOf(int64(10)),
	}
	require.Error(t, cfg.ValidateAndAdjust())
}

func TestConsistentConfigUnsupportedCompression(t *testing.T) {
	t.Parallel()

	cfg := &ConsistentConfig{
		Level:       util.AddressOf("eventual"),
		Compression: util.AddressOf("gzip"),
	}
	require.Error(t, cfg.ValidateAndAdjust())
}

func TestConsistentConfigSpoolDiskQuota(t *testing.T) {
	t.Parallel()

	cfg := &ConsistentConfig{
		Level:          util.AddressOf("eventual"),
		SpoolDiskQuota: util.AddressOf(int64(0)),
	}
	require.Error(t, cfg.ValidateAndAdjust())
}

func TestConsistentConfigInvalidStorageURI(t *testing.T) {
	t.Parallel()

	cfg := &ConsistentConfig{
		Level:   util.AddressOf("eventual"),
		Storage: util.AddressOf("://bad-uri"),
	}
	require.Error(t, cfg.ValidateAndAdjust())
}

func TestConsistentConfigMaskSensitiveData(t *testing.T) {
	t.Parallel()

	cfg := &ConsistentConfig{Storage: util.AddressOf("mysql://user:pass@host:3306/db?password=secret")}
	cfg.MaskSensitiveData()
	require.NotContains(t, *cfg.Storage, "pass@")
	require.NotContains(t, *cfg.Storage, "secret")
	require.Contains(t, *cfg.Storage, "xxxxx")
}
