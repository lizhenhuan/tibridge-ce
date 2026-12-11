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

package messaging

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRouterRegisterAndDispatch(t *testing.T) {
	t.Parallel()

	r := newRouter()
	received := make(chan *TargetMessage, 1)
	r.registerHandler("topic-a", func(ctx context.Context, msg *TargetMessage) error {
		received <- msg
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := make(chan *TargetMessage, 1)
	go r.runDispatch(ctx, out)

	msg := &TargetMessage{Topic: "topic-a"}
	out <- msg

	select {
	case got := <-received:
		require.Same(t, msg, got)
	case <-time.After(2 * time.Second):
		require.Fail(t, "handler was not called")
	}
}

func TestRouterDropsUnknownTopic(t *testing.T) {
	t.Parallel()

	r := newRouter()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := make(chan *TargetMessage, 1)
	done := make(chan struct{})
	go func() {
		r.runDispatch(ctx, out)
		close(done)
	}()

	// No handler is registered, the message is dropped without panic.
	out <- &TargetMessage{Topic: "unknown"}

	// Cancelling stops the dispatcher.
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.Fail(t, "runDispatch did not stop after context cancel")
	}
}

func TestRouterHandlerError(t *testing.T) {
	t.Parallel()

	r := newRouter()
	called := make(chan struct{}, 1)
	r.registerHandler("topic", func(ctx context.Context, msg *TargetMessage) error {
		called <- struct{}{}
		return errors.New("handler error")
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := make(chan *TargetMessage, 1)
	go r.runDispatch(ctx, out)
	out <- &TargetMessage{Topic: "topic"}

	select {
	case <-called:
	case <-time.After(2 * time.Second):
		require.Fail(t, "handler was not called")
	}
}

func TestRouterDeRegister(t *testing.T) {
	t.Parallel()

	r := newRouter()
	handler := func(ctx context.Context, msg *TargetMessage) error { return nil }
	r.registerHandler("topic", handler)
	r.deRegisterHandler("topic")

	r.mu.RLock()
	_, ok := r.handlers["topic"]
	r.mu.RUnlock()
	require.False(t, ok)
}
