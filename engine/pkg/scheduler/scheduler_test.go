// Copyright 2024 PingCAP, Inc.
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

package scheduler

import (
	"math/rand"
	"testing"
	"time"

	"github.com/pingcap/ticdc/pkg/node"
	"github.com/pingcap/ticdc/utils/threadpool"
	"github.com/stretchr/testify/require"
)

type fakeScheduler struct {
	name     string
	executed *int
}

func (s *fakeScheduler) Name() string { return s.name }

func (s *fakeScheduler) Execute() time.Time {
	if s.executed != nil {
		*s.executed++
	}
	return time.Time{}
}

func TestNewControllerRequiresBasicScheduler(t *testing.T) {
	t.Parallel()

	require.Panics(t, func() {
		NewController(map[string]Scheduler{})
	})
}

func TestControllerGetScheduler(t *testing.T) {
	t.Parallel()

	basic := &fakeScheduler{name: BasicScheduler}
	balance := &fakeScheduler{name: BalanceScheduler}
	controller := NewController(map[string]Scheduler{
		BasicScheduler:   basic,
		BalanceScheduler: balance,
	})

	require.Same(t, basic, controller.GetScheduler(BasicScheduler))
	require.Same(t, balance, controller.GetScheduler(BalanceScheduler))
	require.Nil(t, controller.GetScheduler("not-exist"))

	schedulers := controller.GetSchedulers()
	require.Len(t, schedulers, 2)
}

func TestControllerStart(t *testing.T) {
	t.Parallel()

	var executed int
	basic := &fakeScheduler{name: BasicScheduler, executed: &executed}
	checker := &fakeScheduler{name: BalanceScheduler, executed: &executed}
	controller := NewController(map[string]Scheduler{
		BasicScheduler:   basic,
		BalanceScheduler: checker,
	})

	pool := threadpool.NewThreadPool(2)
	defer pool.Stop()

	handles := controller.Start(pool)
	// basic scheduler + checker goroutine.
	require.Len(t, handles, 2)
	for _, h := range handles {
		h.Cancel()
	}
}

func TestCheckBalanceStatus(t *testing.T) {
	t.Parallel()

	nodeA := node.ID("a")
	nodeB := node.ID("b")

	tests := []struct {
		name         string
		nodeTaskSize map[node.ID]int
		allNodes     map[node.ID]*node.Info
		expected     int
	}{
		{
			name:         "no nodes",
			nodeTaskSize: map[node.ID]int{},
			allNodes:     map[node.ID]*node.Info{},
			expected:     0,
		},
		{
			name:         "balanced",
			nodeTaskSize: map[node.ID]int{nodeA: 2, nodeB: 2},
			allNodes:     map[node.ID]*node.Info{nodeA: {}, nodeB: {}},
			expected:     0,
		},
		{
			name:         "imbalanced",
			nodeTaskSize: map[node.ID]int{nodeA: 4, nodeB: 0},
			allNodes:     map[node.ID]*node.Info{nodeA: {}, nodeB: {}},
			expected:     2,
		},
		{
			name:         "absent node counts as empty",
			nodeTaskSize: map[node.ID]int{nodeA: 3},
			allNodes:     map[node.ID]*node.Info{nodeA: {}, nodeB: {}},
			// total = 3, lower limit = 1, so nodeB needs 1.
			expected: 1,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.expected, CheckBalanceStatus(tt.nodeTaskSize, tt.allNodes))
		})
	}
}

func TestRandomizeWorkload(t *testing.T) {
	t.Parallel()

	// A nil rand returns the input unchanged.
	require.Equal(t, 5, randomizeWorkload(nil, 5))

	r := rand.New(rand.NewSource(1))
	got := randomizeWorkload(r, 5)
	// The high bits must equal the input and the low 8 bits are random.
	require.Equal(t, 5, got>>randomPartBitSize)
	require.LessOrEqual(t, got&randomPartMask, randomPartMask)
}
