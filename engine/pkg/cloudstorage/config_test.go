// Copyright 2022 PingCAP, Inc.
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

package cloudstorage

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/pingcap/ticdc/pkg/config"
	"github.com/pingcap/ticdc/pkg/errors"
	"github.com/pingcap/ticdc/pkg/util"
	"github.com/stretchr/testify/require"
)

func TestNewConfigDefaults(t *testing.T) {
	t.Parallel()

	cfg := NewConfig()
	require.Equal(t, defaultWorkerCount, cfg.WorkerCount)
	require.Equal(t, defaultFlushInterval, cfg.FlushInterval)
	require.Equal(t, defaultFileSize, cfg.FileSize)
	require.Equal(t, defaultSpoolDiskQuota, cfg.SpoolDiskQuota)
	require.Equal(t, defaultFileCleanupCronSpec, cfg.FileCleanupCronSpec)
}

func TestGetWorkerCount(t *testing.T) {
	t.Parallel()

	got := 0
	require.NoError(t, getWorkerCount(&urlConfig{}, &got))
	require.Equal(t, 0, got)

	require.Error(t, getWorkerCount(&urlConfig{WorkerCount: util.AddressOf(0)}, &got))
	require.Error(t, getWorkerCount(&urlConfig{WorkerCount: util.AddressOf(-1)}, &got))

	got = 0
	require.NoError(t, getWorkerCount(&urlConfig{WorkerCount: util.AddressOf(10)}, &got))
	require.Equal(t, 10, got)

	require.NoError(t, getWorkerCount(&urlConfig{WorkerCount: util.AddressOf(maxWorkerCount + 1)}, &got))
	require.Equal(t, maxWorkerCount, got)
}

func TestGetFlushInterval(t *testing.T) {
	t.Parallel()

	var got time.Duration
	require.NoError(t, getFlushInterval(&urlConfig{}, &got))
	require.Zero(t, got)

	require.NoError(t, getFlushInterval(&urlConfig{FlushInterval: util.AddressOf("")}, &got))
	require.Zero(t, got)

	require.NoError(t, getFlushInterval(&urlConfig{FlushInterval: util.AddressOf("1s")}, &got))
	require.Equal(t, time.Second, got)

	require.NoError(t, getFlushInterval(&urlConfig{FlushInterval: util.AddressOf("1h")}, &got))
	require.Equal(t, maxFlushInterval, got)

	require.NoError(t, getFlushInterval(&urlConfig{FlushInterval: util.AddressOf("10ms")}, &got))
	require.Equal(t, minFlushInterval, got)

	require.Error(t, getFlushInterval(&urlConfig{FlushInterval: util.AddressOf("bad")}, &got))
}

func TestGetFileSize(t *testing.T) {
	t.Parallel()

	got := 0
	require.NoError(t, getFileSize(&urlConfig{}, &got))
	require.Zero(t, got)

	require.NoError(t, getFileSize(&urlConfig{FileSize: util.AddressOf(100)}, &got))
	require.Equal(t, minFileSize, got)

	require.NoError(t, getFileSize(&urlConfig{FileSize: util.AddressOf(maxFileSize + 1)}, &got))
	require.Equal(t, maxFileSize, got)

	require.NoError(t, getFileSize(&urlConfig{FileSize: util.AddressOf(1024 * 1024)}, &got))
	require.Equal(t, 1024*1024, got)
}

func TestGetSpoolDiskQuota(t *testing.T) {
	t.Parallel()

	var got int64
	require.NoError(t, getSpoolDiskQuota(&urlConfig{}, &got))
	require.Zero(t, got)

	require.Error(t, getSpoolDiskQuota(&urlConfig{SpoolDiskQuota: util.AddressOf(int64(0))}, &got))
	require.Error(t, getSpoolDiskQuota(&urlConfig{SpoolDiskQuota: util.AddressOf(int64(-1))}, &got))

	require.NoError(t, getSpoolDiskQuota(&urlConfig{SpoolDiskQuota: util.AddressOf(int64(100))}, &got))
	require.Equal(t, int64(100), got)
}

func TestGetSpoolBaseDir(t *testing.T) {
	t.Parallel()

	var got string
	require.NoError(t, getSpoolBaseDir(&urlConfig{}, &got))
	require.Empty(t, got)

	require.NoError(t, getSpoolBaseDir(&urlConfig{SpoolBaseDir: util.AddressOf("")}, &got))
	require.Empty(t, got)

	require.Error(t, getSpoolBaseDir(&urlConfig{SpoolBaseDir: util.AddressOf("relative/path")}, &got))

	require.NoError(t, getSpoolBaseDir(&urlConfig{SpoolBaseDir: util.AddressOf("/abs/path")}, &got))
	require.Equal(t, "/abs/path", got)
}

func TestGetUseTableIDAsPath(t *testing.T) {
	t.Parallel()

	var got bool
	require.NoError(t, getUseTableIDAsPath(&urlConfig{}, &got))
	require.False(t, got)

	require.NoError(t, getUseTableIDAsPath(&urlConfig{UseTableIDAsPath: util.AddressOf(true)}, &got))
	require.True(t, got)
}

func TestConfigApplyNilURI(t *testing.T) {
	t.Parallel()

	cfg := NewConfig()
	err := cfg.Apply(context.Background(), nil, &config.SinkConfig{}, false)
	require.Error(t, err)
	require.True(t, errors.ErrStorageSinkInvalidConfig.Equal(err))
}

func TestConfigApplyUnsupportedScheme(t *testing.T) {
	t.Parallel()

	cfg := NewConfig()
	u, err := url.Parse("kafka://host:9092/topic")
	require.NoError(t, err)
	err = cfg.Apply(context.Background(), u, &config.SinkConfig{}, false)
	require.Error(t, err)
	require.True(t, errors.ErrStorageSinkInvalidConfig.Equal(err))
}
