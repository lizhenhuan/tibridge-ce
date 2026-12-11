// Copyright 2026 TenSafe, Inc.
// SPDX-License-Identifier: Apache-2.0
// TenSafe modified this file for TiBridge Community Edition.

package oraclelinks

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckOriginalResultReplayNoRoot(t *testing.T) {
	t.Parallel()

	// An empty root means replay ownership is not tracked, so it never blocks.
	for _, owner := range []string{"", "weird owner!", "..", "."} {
		if err := CheckOriginalResultReplay("", owner); err != nil {
			t.Fatalf("CheckOriginalResultReplay(\"\", %q) = %v, want nil", owner, err)
		}
	}
}

func TestCheckOriginalResultReplayNoClaim(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := CheckOriginalResultReplay(root, "applier"); err != nil {
		t.Fatalf("missing claim should pass, got %v", err)
	}
}

func TestCheckOriginalResultReplayDetectsClaim(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	claimDir := filepath.Join(root, "original-results")
	if err := os.MkdirAll(claimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claimDir, "applier.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CheckOriginalResultReplay(root, "applier"); err == nil {
		t.Fatal("existing claim must block native replay")
	}
}

func TestCheckOriginalResultReplayChecksParentOfIsolatedOwner(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	claimDir := filepath.Join(root, "original-results")
	if err := os.MkdirAll(claimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The parent owner is "applier"; the isolated task appends ".oi.<id>".
	if err := os.WriteFile(filepath.Join(claimDir, "applier.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CheckOriginalResultReplay(root, "applier.oi.42"); err == nil {
		t.Fatal("parent claim must block an isolated child replay")
	}
}

func TestCheckOriginalResultReplayIsolatedOwnerOwnClaim(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	claimDir := filepath.Join(root, "original-results")
	if err := os.MkdirAll(claimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claimDir, "applier.oi.42.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CheckOriginalResultReplay(root, "applier.oi.42"); err == nil {
		t.Fatal("own claim must block replay")
	}
}

func TestCheckOriginalResultReplayInvalidOwner(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, owner := range []string{"", "bad/owner", "..", ".", "spa ce"} {
		if err := CheckOriginalResultReplay(root, owner); err == nil {
			t.Fatalf("owner %q should be rejected", owner)
		}
	}
}

func TestOriginalClaimPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		root    string
		owner   string
		want    string
		wantErr bool
	}{
		{name: "valid", root: "/var/lib/tibridge", owner: "applier_1", want: "/var/lib/tibridge/original-results/applier_1.json"},
		{name: "dots and dashes allowed", root: "/r", owner: "a.b-c", want: "/r/original-results/a.b-c.json"},
		{name: "empty root", root: "", owner: "applier", wantErr: true},
		{name: "empty owner", root: "/r", owner: "", wantErr: true},
		{name: "dot owner", root: "/r", owner: ".", wantErr: true},
		{name: "dotdot owner", root: "/r", owner: "..", wantErr: true},
		{name: "slash owner", root: "/r", owner: "a/b", wantErr: true},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := originalClaimPath(tt.root, tt.owner)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("originalClaimPath(%q, %q) = %q, want error", tt.root, tt.owner, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("originalClaimPath(%q, %q) error: %v", tt.root, tt.owner, err)
			}
			if got != tt.want {
				t.Fatalf("originalClaimPath(%q, %q) = %q, want %q", tt.root, tt.owner, got, tt.want)
			}
		})
	}
}

func TestInvalidIsError(t *testing.T) {
	t.Parallel()

	if Invalid("boom") == nil {
		t.Fatal("Invalid must return a non-nil error")
	}
	if catalogError(nil, "ignored") != nil {
		t.Fatal("catalogError(nil) must return nil")
	}
}
