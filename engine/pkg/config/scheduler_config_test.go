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

package config

import (
	"net/url"
	"testing"
	"time"

	"github.com/pingcap/ticdc/pkg/util"
	"github.com/stretchr/testify/require"
)

func TestSchedulerConfigValidateAndAdjust(t *testing.T) {
	t.Parallel()

	require.NoError(t, NewDefaultSchedulerConfig().ValidateAndAdjust())

	cfg := NewDefaultSchedulerConfig()
	cfg.HeartbeatTick = 0
	require.Error(t, cfg.ValidateAndAdjust())

	cfg = NewDefaultSchedulerConfig()
	cfg.CheckBalanceInterval = TomlDuration(time.Second)
	require.Error(t, cfg.ValidateAndAdjust())

	cfg = NewDefaultSchedulerConfig()
	cfg.BalanceMoveBatchSize = 0
	require.Error(t, cfg.ValidateAndAdjust())
}

func validChangefeedSchedulerConfig() *ChangefeedSchedulerConfig {
	return &ChangefeedSchedulerConfig{
		EnableTableAcrossNodes:     util.AddressOf(true),
		RegionThreshold:            util.AddressOf(100),
		RegionCountPerSpan:         util.AddressOf(10),
		RegionCountRefreshInterval: util.AddressOf(5 * time.Minute),
		WriteKeyThreshold:          util.AddressOf(20 * 1024 * 1024),
		SchedulingTaskCountPerNode: util.AddressOf(1),
		BalanceScoreThreshold:      util.AddressOf(20),
		MinTrafficPercentage:       util.AddressOf(0.8),
		MaxTrafficPercentage:       util.AddressOf(1.25),
	}
}

func TestChangefeedSchedulerConfigValidateAndAdjustDisabled(t *testing.T) {
	t.Parallel()

	cfg := &ChangefeedSchedulerConfig{EnableTableAcrossNodes: util.AddressOf(false)}
	require.NoError(t, cfg.ValidateAndAdjust(nil))
}

func TestChangefeedSchedulerConfigValidateAndAdjustValid(t *testing.T) {
	t.Parallel()

	cfg := validChangefeedSchedulerConfig()
	require.NoError(t, cfg.ValidateAndAdjust(&url.URL{Scheme: "kafka"}))
}

func TestChangefeedSchedulerConfigValidateAndAdjustErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(*ChangefeedSchedulerConfig)
	}{
		{name: "negative region threshold", mutate: func(c *ChangefeedSchedulerConfig) { c.RegionThreshold = util.AddressOf(-1) }},
		{name: "negative write key threshold", mutate: func(c *ChangefeedSchedulerConfig) { c.WriteKeyThreshold = util.AddressOf(-1) }},
		{name: "negative scheduling task count", mutate: func(c *ChangefeedSchedulerConfig) { c.SchedulingTaskCountPerNode = util.AddressOf(-1) }},
		{name: "zero region count per span", mutate: func(c *ChangefeedSchedulerConfig) { c.RegionCountPerSpan = util.AddressOf(0) }},
		{name: "nil refresh interval", mutate: func(c *ChangefeedSchedulerConfig) { c.RegionCountRefreshInterval = nil }},
		{name: "zero balance score", mutate: func(c *ChangefeedSchedulerConfig) { c.BalanceScoreThreshold = util.AddressOf(0) }},
		{name: "min traffic percentage one", mutate: func(c *ChangefeedSchedulerConfig) { c.MinTrafficPercentage = util.AddressOf(1.0) }},
		{name: "max traffic percentage one", mutate: func(c *ChangefeedSchedulerConfig) { c.MaxTrafficPercentage = util.AddressOf(1.0) }},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := validChangefeedSchedulerConfig()
			tt.mutate(cfg)
			require.Error(t, cfg.ValidateAndAdjust(&url.URL{Scheme: "kafka"}))
		})
	}
}

func TestChangefeedSchedulerConfigAdjustWriteKeyThreshold(t *testing.T) {
	t.Parallel()

	cfg := validChangefeedSchedulerConfig()
	cfg.WriteKeyThreshold = util.AddressOf(100)
	require.NoError(t, cfg.ValidateAndAdjust(&url.URL{Scheme: "kafka"}))
	require.Equal(t, MinWriteKeyThreshold, *cfg.WriteKeyThreshold)
}

func TestChangefeedSchedulerConfigAdjustRegionCountPerSpan(t *testing.T) {
	t.Parallel()

	cfg := validChangefeedSchedulerConfig()
	cfg.RegionThreshold = util.AddressOf(10)
	cfg.RegionCountPerSpan = util.AddressOf(100)
	require.NoError(t, cfg.ValidateAndAdjust(&url.URL{Scheme: "kafka"}))
	require.Equal(t, 10, *cfg.RegionCountPerSpan)
}

func TestChangefeedSchedulerConfigEnableSplittableCheck(t *testing.T) {
	t.Parallel()

	// MySQL-compatible sink without force-split enables the check.
	cfg := validChangefeedSchedulerConfig()
	require.NoError(t, cfg.ValidateAndAdjust(&url.URL{Scheme: "mysql"}))
	require.True(t, *cfg.EnableSplittableCheck)

	// force-split disables the check.
	cfg = validChangefeedSchedulerConfig()
	cfg.ForceSplit = util.AddressOf(true)
	require.NoError(t, cfg.ValidateAndAdjust(&url.URL{Scheme: "mysql"}))
	require.False(t, *cfg.EnableSplittableCheck)
}

func TestChangefeedSchedulerConfigFillMissingWithDefaults(t *testing.T) {
	t.Parallel()

	defaultCfg := validChangefeedSchedulerConfig()
	cfg := &ChangefeedSchedulerConfig{EnableTableAcrossNodes: util.AddressOf(true)}
	cfg.FillMissingWithDefaults(defaultCfg)
	require.Equal(t, *defaultCfg.RegionThreshold, *cfg.RegionThreshold)
	require.Equal(t, *defaultCfg.RegionCountPerSpan, *cfg.RegionCountPerSpan)
	require.Equal(t, *defaultCfg.RegionCountRefreshInterval, *cfg.RegionCountRefreshInterval)
	require.Equal(t, *defaultCfg.BalanceScoreThreshold, *cfg.BalanceScoreThreshold)

	// Nil receiver is a no-op.
	var nilCfg *ChangefeedSchedulerConfig
	require.NotPanics(t, func() { nilCfg.FillMissingWithDefaults(defaultCfg) })
}
