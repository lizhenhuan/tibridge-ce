// Copyright 2024 PingCAP, Inc.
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
	"time"

	"github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestCaptureInfoMarshalUnmarshal(t *testing.T) {
	t.Parallel()

	info := &CaptureInfo{
		ID:                        "capture-1",
		AdvertiseAddr:             "127.0.0.1:8300",
		Version:                   "v1",
		GitHash:                   "hash",
		DeployPath:                "/deploy",
		StartTimestamp:            123,
		IsNewArch:                 true,
		WriteLeaseProtocolVersion: 2,
		WriteStopped:              true,
	}
	data, err := info.Marshal()
	require.NoError(t, err)

	var decoded CaptureInfo
	require.NoError(t, decoded.Unmarshal(data))
	require.Equal(t, *info, decoded)
}

func TestCaptureInfoUnmarshalInvalid(t *testing.T) {
	t.Parallel()

	var info CaptureInfo
	err := info.Unmarshal([]byte("not-json"))
	require.Error(t, err)
	code, ok := errors.RFCCode(err)
	require.True(t, ok)
	require.Equal(t, errors.ErrUnmarshalFailed.RFCCode(), code)
}

func TestTaskPositionMarshalUnmarshal(t *testing.T) {
	t.Parallel()

	tp := &TaskPosition{
		CheckPointTs: 100,
		ResolvedTs:   200,
		Count:        3,
		Error:        &RunningError{Addr: "addr", Code: "code", Message: "msg"},
	}
	data, err := tp.Marshal()
	require.NoError(t, err)
	require.NotEmpty(t, data)
	require.Equal(t, data, tp.String())

	var decoded TaskPosition
	require.NoError(t, decoded.Unmarshal([]byte(data)))
	require.Equal(t, tp.CheckPointTs, decoded.CheckPointTs)
	require.Equal(t, tp.ResolvedTs, decoded.ResolvedTs)
	require.Equal(t, tp.Count, decoded.Count)
	require.NotNil(t, decoded.Error)
	require.Equal(t, tp.Error.Addr, decoded.Error.Addr)
	require.Equal(t, tp.Error.Code, decoded.Error.Code)
	require.Equal(t, tp.Error.Message, decoded.Error.Message)
}

func TestTaskPositionClone(t *testing.T) {
	t.Parallel()

	tp := &TaskPosition{
		CheckPointTs: 100,
		ResolvedTs:   200,
		Count:        3,
		Error:        &RunningError{Addr: "addr"},
		Warning:      &RunningError{Message: "warn"},
	}
	clone := tp.Clone()
	require.Equal(t, *tp, *clone)
	require.NotSame(t, tp.Error, clone.Error)
	require.NotSame(t, tp.Warning, clone.Warning)

	// Mutating the clone does not affect the original.
	clone.Error.Addr = "other"
	require.Equal(t, "addr", tp.Error.Addr)
}

func TestUpstreamInfoMarshalUnmarshal(t *testing.T) {
	t.Parallel()

	info := &UpstreamInfo{
		ID:            7,
		PDEndpoints:   "http://127.0.0.1:2379",
		KeyPath:       "/key",
		CertPath:      "/cert",
		CAPath:        "/ca",
		CertAllowedCN: []string{"cn1", "cn2"},
	}
	data, err := info.Marshal()
	require.NoError(t, err)

	var decoded UpstreamInfo
	require.NoError(t, decoded.Unmarshal(data))
	require.Equal(t, *info, decoded)
}

func TestUpstreamInfoClone(t *testing.T) {
	t.Parallel()

	info := &UpstreamInfo{ID: 7, CertAllowedCN: []string{"cn"}}
	clone, err := info.Clone()
	require.NoError(t, err)
	require.Equal(t, info, clone)
	require.NotSame(t, info, clone)
}

func TestSorterConfigValidateAndAdjust(t *testing.T) {
	t.Parallel()

	require.NoError(t, (&SorterConfig{CacheSizeInMB: 128}).ValidateAndAdjust())
	require.Error(t, (&SorterConfig{CacheSizeInMB: 7}).ValidateAndAdjust())
	// Overflowing int64.
	require.Error(t, (&SorterConfig{CacheSizeInMB: ^uint64(0)}).ValidateAndAdjust())
}

func TestKVClientConfig(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultKVClientConfig()
	require.NoError(t, cfg.ValidateAndAdjust())
	require.Equal(t, uint(8), cfg.WorkerConcurrent)
	require.Equal(t, time.Minute, time.Duration(cfg.RegionRetryDuration))

	cfg.RegionScanLimit = 0
	err := cfg.ValidateAndAdjust()
	require.Error(t, err)
	require.True(t, errors.ErrInvalidServerOption.Equal(err))

	cfg = NewDefaultKVClientConfig()
	cfg.RegionRetryDuration = 0
	require.Error(t, cfg.ValidateAndAdjust())
}

func TestNewDefaultFilterConfig(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultFilterConfig()
	require.Equal(t, []string{"*.*"}, cfg.Rules)
	require.NotNil(t, cfg.IgnoreTxnStartTs)
	require.NotNil(t, cfg.EventFilters)
}

func TestNewDefaultGrpcServerConfig(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultGrpcServerConfig()
	require.Equal(t, 30*time.Second, cfg.KeepAliveTime)
	require.Equal(t, 10*time.Second, cfg.KeepAliveTimeout)
	require.Equal(t, 256*1024*1024, cfg.MaxRecvMsgSize)
}

func TestDBConfigValidateAndAdjust(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultDBConfig()
	require.NoError(t, cfg.ValidateAndAdjust())
	require.Equal(t, "snappy", cfg.Compression)

	cfg.Compression = "lz4"
	err := cfg.ValidateAndAdjust()
	require.Error(t, err)
	require.True(t, errors.ErrIllegalSorterParameter.Equal(err))
}

func TestNewDefaultMessageCenterConfig(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultMessageCenterConfig("127.0.0.1:8300")
	require.Equal(t, "127.0.0.1:8300", cfg.Addr)
	require.Equal(t, defaultCacheSize, cfg.CacheChannelSize)
}
