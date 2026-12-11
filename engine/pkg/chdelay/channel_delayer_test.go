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

package chdelay

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestChannelDelayerDelays(t *testing.T) {
	t.Parallel()

	in := make(chan int, 1)
	delay := 100 * time.Millisecond
	delayer := NewChannelDelayer[int](delay, in, 10, 10)
	defer delayer.Close()

	in <- 1

	// The element must not be immediately available.
	select {
	case v := <-delayer.Out():
		require.Failf(t, "element arrived too early", "got %d", v)
	case <-time.After(20 * time.Millisecond):
	}

	// After the delay it must be delivered.
	select {
	case v := <-delayer.Out():
		require.Equal(t, 1, v)
	case <-time.After(2 * time.Second):
		require.Fail(t, "element was not delivered after the delay")
	}
}

func TestChannelDelayerOrdering(t *testing.T) {
	t.Parallel()

	in := make(chan int, 10)
	delayer := NewChannelDelayer[int](10*time.Millisecond, in, 10, 10)
	defer delayer.Close()

	for i := 0; i < 5; i++ {
		in <- i
	}

	for i := 0; i < 5; i++ {
		select {
		case v := <-delayer.Out():
			require.Equal(t, i, v)
		case <-time.After(2 * time.Second):
			require.Failf(t, "timed out waiting for element", "index %d", i)
		}
	}
}

func TestChannelDelayerClose(t *testing.T) {
	t.Parallel()

	in := make(chan int)
	delayer := NewChannelDelayer[int](time.Millisecond, in, 1, 1)
	// Close must not block and must close the output channel.
	delayer.Close()

	_, ok := <-delayer.Out()
	require.False(t, ok)
}
