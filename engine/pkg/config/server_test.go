// Copyright 2020 PingCAP, Inc.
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
	"encoding/json"
	"testing"
	"time"

	cerror "github.com/pingcap/ticdc/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestIsValidClusterID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		clusterID string
		expected  bool
	}{
		{name: "simple", clusterID: "cluster", expected: true},
		{name: "with dashes", clusterID: "simple-cluster-id", expected: true},
		{name: "with digits", clusterID: "cluster123", expected: true},
		{name: "empty", clusterID: "", expected: false},
		{name: "starts with dash", clusterID: "-cluster", expected: false},
		{name: "double dash", clusterID: "a--b", expected: false},
		{name: "underscore", clusterID: "a_b", expected: false},
		{name: "reserved owner", clusterID: "owner", expected: false},
		{name: "reserved meta", clusterID: "meta", expected: false},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, isValidClusterID(tt.clusterID))
		})
	}
}

func TestTomlDurationUnmarshalText(t *testing.T) {
	t.Parallel()

	var d TomlDuration
	require.NoError(t, d.UnmarshalText([]byte("1.5s")))
	require.Equal(t, TomlDuration(1500*time.Millisecond), d)

	require.Error(t, d.UnmarshalText([]byte("not-a-duration")))
}

func TestTomlDurationUnmarshalJSON(t *testing.T) {
	t.Parallel()

	var d TomlDuration
	require.NoError(t, json.Unmarshal([]byte("1000"), &d))
	require.Equal(t, TomlDuration(1000), d)
}

func TestServerConfigMarshalUnmarshal(t *testing.T) {
	t.Parallel()

	cfg := GetDefaultServerConfig()
	data, err := cfg.Marshal()
	require.NoError(t, err)
	require.NotEmpty(t, data)
	require.Equal(t, data, cfg.String())

	var decoded ServerConfig
	require.NoError(t, decoded.Unmarshal([]byte(data)))
	require.Equal(t, *cfg, decoded)
}

func TestServerConfigUnmarshalInvalid(t *testing.T) {
	t.Parallel()

	var cfg ServerConfig
	err := cfg.Unmarshal([]byte("not-json"))
	require.Error(t, err)
	code, ok := cerror.RFCCode(err)
	require.True(t, ok)
	require.Equal(t, cerror.ErrDecodeFailed.RFCCode(), code)
}

func TestServerConfigClone(t *testing.T) {
	t.Parallel()

	cfg := GetDefaultServerConfig()
	clone := cfg.Clone()
	require.Equal(t, cfg, clone)
	require.NotSame(t, cfg, clone)

	// Mutating the clone must not affect the original.
	clone.ClusterID = "other"
	require.NotEqual(t, cfg.ClusterID, clone.ClusterID)
}

func TestServerConfigValidateAndAdjustDefault(t *testing.T) {
	t.Parallel()

	cfg := GetDefaultServerConfig()
	require.NoError(t, cfg.ValidateAndAdjust())
	require.Equal(t, cfg.Addr, cfg.AdvertiseAddr)
}

func TestServerConfigValidateAndAdjustErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(*ServerConfig)
	}{
		{name: "empty cluster id", mutate: func(c *ServerConfig) { c.ClusterID = "" }},
		{name: "reserved cluster id", mutate: func(c *ServerConfig) { c.ClusterID = "owner" }},
		{name: "empty addr", mutate: func(c *ServerConfig) { c.Addr = "" }},
		{name: "unspecified advertise ip", mutate: func(c *ServerConfig) { c.AdvertiseAddr = "0.0.0.0:8300" }},
		{name: "advertise without port", mutate: func(c *ServerConfig) { c.AdvertiseAddr = "noport" }},
		{name: "zero gc ttl", mutate: func(c *ServerConfig) { c.GcTTL = 0 }},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := GetDefaultServerConfig()
			tt.mutate(cfg)
			err := cfg.ValidateAndAdjust()
			require.Error(t, err)
			require.True(t, cerror.ErrInvalidServerOption.Equal(err))
		})
	}
}

func TestServerConfigValidateAndAdjustSmallSessionTTL(t *testing.T) {
	t.Parallel()

	cfg := GetDefaultServerConfig()
	cfg.CaptureSessionTTL = 1
	require.NoError(t, cfg.ValidateAndAdjust())
	require.Equal(t, 10, cfg.CaptureSessionTTL)
}
