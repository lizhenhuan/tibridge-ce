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

package node

import (
	"testing"
	"time"

	"github.com/pingcap/ticdc/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestID(t *testing.T) {
	t.Parallel()

	require.True(t, ID("").IsEmpty())
	require.False(t, ID("abc").IsEmpty())
	require.Equal(t, "abc", ID("abc").String())
	require.Equal(t, int64(3), ID("abc").GetSize())
}

func TestNewID(t *testing.T) {
	t.Parallel()

	id := NewID()
	require.False(t, id.IsEmpty())
	require.NotEqual(t, id, NewID())
}

func TestNewInfo(t *testing.T) {
	t.Parallel()

	info := NewInfo("127.0.0.1:8300", "/deploy")
	require.False(t, info.ID.IsEmpty())
	require.Equal(t, "127.0.0.1:8300", info.AdvertiseAddr)
	require.Equal(t, "/deploy", info.DeployPath)
	require.NotZero(t, info.StartTimestamp)
	require.Contains(t, info.String(), "127.0.0.1:8300")
}

func TestInfoMarshalUnmarshal(t *testing.T) {
	t.Parallel()

	info := &Info{
		ID:             "node-1",
		AdvertiseAddr:  "127.0.0.1:8300",
		Version:        "v1.0.0",
		GitHash:        "deadbeef",
		DeployPath:     "/deploy",
		StartTimestamp: 12345,
		Epoch:          3,
	}
	data, err := info.Marshal()
	require.NoError(t, err)
	require.NotEmpty(t, data)

	var decoded Info
	require.NoError(t, decoded.Unmarshal(data))
	require.Equal(t, *info, decoded)
}

func TestInfoUnmarshalInvalid(t *testing.T) {
	t.Parallel()

	var info Info
	err := info.Unmarshal([]byte("not-json"))
	require.Error(t, err)
}

func TestCaptureInfoToNodeInfo(t *testing.T) {
	t.Parallel()

	captureInfo := &config.CaptureInfo{
		ID:             "cap-1",
		AdvertiseAddr:  "10.0.0.1:8300",
		Version:        "v2",
		GitHash:        "cafebabe",
		DeployPath:     "/opt/ticdc",
		StartTimestamp: 999,
	}
	nodeInfo := CaptureInfoToNodeInfo(captureInfo)
	require.Equal(t, ID("cap-1"), nodeInfo.ID)
	require.Equal(t, captureInfo.AdvertiseAddr, nodeInfo.AdvertiseAddr)
	require.Equal(t, captureInfo.Version, nodeInfo.Version)
	require.Equal(t, captureInfo.GitHash, nodeInfo.GitHash)
	require.Equal(t, captureInfo.DeployPath, nodeInfo.DeployPath)
	require.Equal(t, captureInfo.StartTimestamp, nodeInfo.StartTimestamp)
	require.Zero(t, nodeInfo.Epoch)
}

func TestStatus(t *testing.T) {
	t.Parallel()

	info := &Info{ID: "n1"}
	status := NewStatus[int](info)
	require.Same(t, info, status.GetNodeInfo())
	require.False(t, status.Initialized())
	require.Nil(t, status.GetResponse())

	status.SetResponse(intPtr(42))
	require.True(t, status.Initialized())
	require.Equal(t, 42, *status.GetResponse())

	status.ClearResponse()
	require.Nil(t, status.GetResponse())
	// Clearing the response does not reset the state.
	require.True(t, status.Initialized())
}

func TestStatusBootstrapTime(t *testing.T) {
	t.Parallel()

	status := NewStatus[int](&Info{ID: "n1"})
	require.True(t, status.GetLastBootstrapTime().IsZero())

	now := time.Now()
	status.SetLastBootstrapTime(now)
	require.Equal(t, now, status.GetLastBootstrapTime())
}

func intPtr(v int) *int {
	return &v
}
