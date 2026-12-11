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

package orchestrator

import (
	"errors"
	"fmt"
	"testing"

	cerror "github.com/pingcap/ticdc/pkg/errors"
	"github.com/pingcap/ticdc/pkg/orchestrator/util"
	"github.com/stretchr/testify/require"
)

func setPatch(key, value string) *SingleDataPatch {
	return &SingleDataPatch{
		Key: util.NewEtcdKey(key),
		Func: func(old []byte) ([]byte, bool, error) {
			return []byte(value), true, nil
		},
	}
}

func TestGetChangedState(t *testing.T) {
	t.Parallel()

	keyA := util.NewEtcdKey("a")
	state := map[util.EtcdKey][]byte{keyA: []byte("old")}
	patches := []DataPatch{
		&SingleDataPatch{
			Key: keyA,
			Func: func(old []byte) ([]byte, bool, error) {
				require.Equal(t, []byte("old"), old)
				return []byte("new"), true, nil
			},
		},
	}

	changedState, changedSize, err := getChangedState(state, patches)
	require.NoError(t, err)
	require.Equal(t, []byte("new"), changedState[keyA])
	require.Equal(t, len("a")*2+len("new"), changedSize)
	require.Equal(t, []byte("new"), state[keyA])
}

func TestGetChangedStateNoChange(t *testing.T) {
	t.Parallel()

	keyA := util.NewEtcdKey("a")
	state := map[util.EtcdKey][]byte{}
	patches := []DataPatch{
		&SingleDataPatch{
			Key: keyA,
			Func: func(old []byte) ([]byte, bool, error) {
				return nil, false, nil
			},
		},
	}

	changedState, changedSize, err := getChangedState(state, patches)
	require.NoError(t, err)
	require.Empty(t, changedState)
	require.Zero(t, changedSize)
}

func TestGetChangedStateDelete(t *testing.T) {
	t.Parallel()

	keyA := util.NewEtcdKey("a")
	state := map[util.EtcdKey][]byte{keyA: []byte("old")}
	patches := []DataPatch{
		&SingleDataPatch{
			Key: keyA,
			Func: func(old []byte) ([]byte, bool, error) {
				return nil, true, nil
			},
		},
	}

	changedState, changedSize, err := getChangedState(state, patches)
	require.NoError(t, err)
	require.Contains(t, changedState, keyA)
	require.NotContains(t, state, keyA)
	require.Equal(t, len("a")*2, changedSize)
}

func TestGetChangedStateIgnoreError(t *testing.T) {
	t.Parallel()

	keyA := util.NewEtcdKey("a")
	state := map[util.EtcdKey][]byte{}
	patches := []DataPatch{
		&SingleDataPatch{
			Key: keyA,
			Func: func(old []byte) ([]byte, bool, error) {
				return nil, false, cerror.ErrEtcdIgnore.GenWithStackByArgs()
			},
		},
	}

	changedState, _, err := getChangedState(state, patches)
	require.NoError(t, err)
	require.Empty(t, changedState)
}

func TestGetChangedStateError(t *testing.T) {
	t.Parallel()

	keyA := util.NewEtcdKey("a")
	state := map[util.EtcdKey][]byte{}
	patches := []DataPatch{
		&SingleDataPatch{
			Key: keyA,
			Func: func(old []byte) ([]byte, bool, error) {
				return nil, false, errors.New("boom")
			},
		},
	}

	_, _, err := getChangedState(state, patches)
	require.Error(t, err)
}

func TestGetBatchChangedState(t *testing.T) {
	t.Parallel()

	state := map[util.EtcdKey][]byte{}
	group1 := []DataPatch{setPatch("a", "1")}
	group2 := []DataPatch{setPatch("b", "22")}

	batchState, num, totalSize, err := getBatchChangedState(state, [][]DataPatch{group1, group2})
	require.NoError(t, err)
	require.Equal(t, 2, num)
	require.Equal(t, []byte("1"), batchState[util.NewEtcdKey("a")])
	require.Equal(t, []byte("22"), batchState[util.NewEtcdKey("b")])
	require.Equal(t, len("a")*2+1+len("b")*2+2, totalSize)
}

func TestGetBatchChangedStateTooManyOps(t *testing.T) {
	t.Parallel()

	state := map[util.EtcdKey][]byte{}
	patches := make([]DataPatch, 0, etcdTxnMaxOps+1)
	for i := 0; i <= etcdTxnMaxOps; i++ {
		patches = append(patches, setPatch(fmt.Sprintf("key-%d", i), "v"))
	}

	_, _, _, err := getBatchChangedState(state, [][]DataPatch{patches})
	require.Error(t, err)
	require.True(t, cerror.ErrEtcdTxnOpsExceed.Equal(err))
}

func TestGetBatchChangedStateTooLarge(t *testing.T) {
	t.Parallel()

	state := map[util.EtcdKey][]byte{}
	bigValue := make([]byte, etcdTxnMaxSize+1)
	patches := []DataPatch{setPatch("k", string(bigValue))}

	_, _, _, err := getBatchChangedState(state, [][]DataPatch{patches})
	require.Error(t, err)
	require.True(t, cerror.ErrEtcdTxnSizeExceed.Equal(err))
}
