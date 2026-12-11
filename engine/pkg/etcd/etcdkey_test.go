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

package etcd

import (
	"testing"

	"github.com/pingcap/ticdc/pkg/common"
	cerror "github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestBaseKey(t *testing.T) {
	t.Parallel()

	require.Equal(t, "/tidb/cdc/cluster", BaseKey("cluster"))
	require.Equal(t, "/tidb/cdc_new/cluster", NewCDCBaseKey("cluster"))
	require.Equal(t, "/tidb/cdc/cluster/ks", KeyspacePrefix("cluster", "ks"))
}

func TestCDCKeyStringAndParse(t *testing.T) {
	t.Parallel()

	const clusterID = "cluster-1"
	const keyspace = "ks1"
	const captureID = "cap-1"

	tests := []struct {
		name     string
		key      CDCKey
		expected string
	}{
		{
			name:     "owner without lease",
			key:      CDCKey{Tp: CDCKeyTypeOwner, ClusterID: clusterID},
			expected: "/tidb/cdc/cluster-1/__cdc_meta__/owner",
		},
		{
			name:     "owner with lease",
			key:      CDCKey{Tp: CDCKeyTypeOwner, ClusterID: clusterID, OwnerLeaseID: "lease-1"},
			expected: "/tidb/cdc/cluster-1/__cdc_meta__/owner/lease-1",
		},
		{
			name:     "capture",
			key:      CDCKey{Tp: CDCKeyTypeCapture, ClusterID: clusterID, CaptureID: captureID},
			expected: "/tidb/cdc/cluster-1/__cdc_meta__/capture/cap-1",
		},
		{
			name:     "meta version",
			key:      CDCKey{Tp: CDCKeyTypeMetaVersion, ClusterID: clusterID},
			expected: "/tidb/cdc/cluster-1/__cdc_meta__/meta/meta-version",
		},
		{
			name: "changefeed info",
			key: CDCKey{
				Tp:           CDCKeyTypeChangefeedInfo,
				ClusterID:    clusterID,
				Keyspace:     keyspace,
				ChangefeedID: common.NewChangeFeedIDWithDisplayName(common.NewChangeFeedDisplayName("cf1", keyspace)),
			},
			expected: "/tidb/cdc/cluster-1/ks1/changefeed/info/cf1",
		},
		{
			name: "changefeed status",
			key: CDCKey{
				Tp:           CDCKeyTypeChangeFeedStatus,
				ClusterID:    clusterID,
				Keyspace:     keyspace,
				ChangefeedID: common.NewChangeFeedIDWithDisplayName(common.NewChangeFeedDisplayName("cf1", keyspace)),
			},
			expected: "/tidb/cdc/cluster-1/ks1/changefeed/status/cf1",
		},
		{
			name: "task position",
			key: CDCKey{
				Tp:           CDCKeyTypeTaskPosition,
				ClusterID:    clusterID,
				Keyspace:     keyspace,
				CaptureID:    captureID,
				ChangefeedID: common.NewChangeFeedIDWithDisplayName(common.NewChangeFeedDisplayName("cf1", keyspace)),
			},
			expected: "/tidb/cdc/cluster-1/ks1/task/position/cap-1/cf1",
		},
		{
			name:     "upstream",
			key:      CDCKey{Tp: CDCKeyTypeUpStream, ClusterID: clusterID, Keyspace: keyspace, UpstreamID: 12345},
			expected: "/tidb/cdc/cluster-1/ks1/upstream/12345",
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			raw := tt.key.String()
			require.Equal(t, tt.expected, raw)

			var parsed CDCKey
			require.NoError(t, parsed.Parse(clusterID, raw))
			require.Equal(t, tt.key.Tp, parsed.Tp)
			require.Equal(t, clusterID, parsed.ClusterID)
			require.Equal(t, tt.key.CaptureID, parsed.CaptureID)
			require.Equal(t, tt.key.OwnerLeaseID, parsed.OwnerLeaseID)
			require.Equal(t, tt.key.Keyspace, parsed.Keyspace)
			require.Equal(t, tt.key.UpstreamID, parsed.UpstreamID)
			require.Equal(t, tt.key.ChangefeedID.Name(), parsed.ChangefeedID.Name())
			require.Equal(t, tt.key.ChangefeedID.Keyspace(), parsed.ChangefeedID.Keyspace())
		})
	}
}

func TestCDCKeyParseInvalidPrefix(t *testing.T) {
	t.Parallel()

	var k CDCKey
	err := k.Parse("cluster-1", "/wrong/prefix")
	require.Error(t, err)
	require.True(t, cerror.ErrInvalidEtcdKey.Equal(err))
}

func TestCDCKeyParseUnknownMeta(t *testing.T) {
	t.Parallel()

	var k CDCKey
	err := k.Parse("cluster-1", "/tidb/cdc/cluster-1/__cdc_meta__/unknown")
	require.Error(t, err)
	require.True(t, cerror.ErrInvalidEtcdKey.Equal(err))
}

func TestCDCKeyParseUnknownKeyspaceKey(t *testing.T) {
	t.Parallel()

	var k CDCKey
	err := k.Parse("cluster-1", "/tidb/cdc/cluster-1/ks1/unknown")
	require.Error(t, err)
	require.True(t, cerror.ErrInvalidEtcdKey.Equal(err))
}

func TestCDCKeyParseInvalidUpstreamID(t *testing.T) {
	t.Parallel()

	var k CDCKey
	err := k.Parse("cluster-1", "/tidb/cdc/cluster-1/ks1/upstream/not-a-number")
	require.Error(t, err)
}

func TestCDCKeyParseInvalidTaskPosition(t *testing.T) {
	t.Parallel()

	var k CDCKey
	// Missing the changefeed name segment.
	err := k.Parse("cluster-1", "/tidb/cdc/cluster-1/ks1/task/position/cap-1")
	require.Error(t, err)
	require.True(t, cerror.ErrInvalidEtcdKey.Equal(err))
}

func TestGetRevisionFromWatchOpts(t *testing.T) {
	t.Parallel()

	// No options yields revision 0.
	require.Equal(t, int64(0), getRevisionFromWatchOpts())
}
