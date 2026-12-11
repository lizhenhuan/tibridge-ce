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

package pdutil

import (
	"context"
	"testing"

	"github.com/pingcap/ticdc/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestGetSourceIDNilClient(t *testing.T) {
	t.Parallel()

	sourceID, err := GetSourceID(context.Background(), nil)
	require.NoError(t, err)
	require.Equal(t, uint64(config.DefaultTiDBSourceID), sourceID)
}

func TestGenerateChangefeedEpochNilClient(t *testing.T) {
	t.Parallel()

	epoch := GenerateChangefeedEpoch(context.Background(), nil)
	require.NotZero(t, epoch)
}
