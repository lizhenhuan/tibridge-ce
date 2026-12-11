// Copyright 2026 TenSafe, Inc.
// Licensed under the Apache License, Version 2.0.

package runtimeguard

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestTransactionFence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	if HasTransactionFence(ctx) {
		t.Fatal("a bare context has no transaction fence")
	}

	var calls int
	fence := func(context.Context, *sql.Tx) error {
		calls++
		return nil
	}
	ctx = WithTransactionFence(ctx, fence)
	if !HasTransactionFence(ctx) {
		t.Fatal("WithTransactionFence must install a fence")
	}

	// Protect runs the fence before anything else. A nil transaction is fine
	// here because the guard ignores it.
	if err := Protect(ctx, nil, "", nil); err != nil {
		t.Fatalf("Protect: %v", err)
	}
	if calls != 1 {
		t.Fatalf("fence called %d times, want 1", calls)
	}
}

func TestTransactionFenceErrorStopsProtection(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("not the owner")
	ctx := WithTransactionFence(context.Background(), func(context.Context, *sql.Tx) error {
		return sentinel
	})
	err := Protect(ctx, nil, "mysql", []string{"db.t"})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Protect error = %v, want %v", err, sentinel)
	}
}

func TestWithTransactionFenceReplacesGuard(t *testing.T) {
	t.Parallel()

	var ran []string
	first := WithTransactionFence(context.Background(), func(context.Context, *sql.Tx) error {
		ran = append(ran, "first")
		return nil
	})
	second := WithTransactionFence(first, func(context.Context, *sql.Tx) error {
		ran = append(ran, "second")
		return nil
	})
	if err := Protect(second, nil, "", nil); err != nil {
		t.Fatalf("Protect: %v", err)
	}
	if len(ran) != 1 || ran[0] != "second" {
		t.Fatalf("guards run = %v, want only the newest", ran)
	}
}

func TestViolation(t *testing.T) {
	t.Parallel()

	cause := errors.New("trigger found")
	v := &Violation{Table: "app.orders", cause: cause}
	if v.Error() != cause.Error() {
		t.Fatalf("Violation.Error = %q", v.Error())
	}
	if !errors.Is(v, cause) {
		t.Fatal("Violation must unwrap to its cause")
	}
}
