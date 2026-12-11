// Copyright 2026 TenSafe, Inc.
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

package greenplum

import (
	"testing"

	"github.com/pingcap/ticdc/pkg/externalsource"
)

func TestParseVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		text string
		want Version
		ok   bool
	}{
		{
			text: "PostgreSQL 9.4.24 (Greenplum Database 6.5.0 build commit:abc) on x86_64",
			want: Version{Major: 6, Minor: 5, Patch: 0},
			ok:   true,
		},
		{
			text: "PostgreSQL 12.12 (Greenplum Database 7.1.0 build dev) on x86_64",
			want: Version{Major: 7, Minor: 1, Patch: 0},
			ok:   true,
		},
		{text: "PostgreSQL 15.3 on x86_64", ok: false},
		{text: "", ok: false},
		{text: "Greenplum Database", ok: false},
	}
	for _, tt := range tests {
		got, ok := ParseVersion(tt.text)
		if ok != tt.ok || got != tt.want {
			t.Fatalf("ParseVersion(%q) = (%+v,%v), want (%+v,%v)", tt.text, got, ok, tt.want, tt.ok)
		}
	}
}

func TestVersionString(t *testing.T) {
	t.Parallel()

	if got := (Version{Major: 6, Minor: 5, Patch: 12}).String(); got != "6.5.12" {
		t.Fatalf("Version.String = %q", got)
	}
}

func TestSnapshotAndStreamPositions(t *testing.T) {
	t.Parallel()

	for _, mode := range []Mode{ModeWAL, ModeQuery} {
		snap := SnapshotPosition(mode)
		stream := StreamPosition(mode)
		if snap.File == "" || stream.File == "" {
			t.Fatalf("mode %q has empty position files", mode)
		}
		if snap.File == stream.File {
			t.Fatalf("mode %q snapshot and stream share the file %q", mode, snap.File)
		}
	}
	// Unknown modes are treated like WAL.
	if SnapshotPosition(Mode("other")) != SnapshotPosition(ModeWAL) {
		t.Fatal("unknown mode must use the WAL snapshot position")
	}
	if StreamPosition(Mode("other")) != StreamPosition(ModeWAL) {
		t.Fatal("unknown mode must use the WAL stream position")
	}
	if SnapshotPosition(ModeQuery) != (externalsource.Position{File: querySnapshotPositionFile}) {
		t.Fatal("query snapshot position is wrong")
	}
}

func TestSegmentString(t *testing.T) {
	t.Parallel()

	s := Segment{Content: 3, Host: "seg3", Port: 6000}
	if got := s.String(); got != "segment 3 (seg3:6000)" {
		t.Fatalf("Segment.String = %q", got)
	}
}

func TestConnConfig(t *testing.T) {
	t.Parallel()

	cfg, err := ConnConfig("gp.coord:5432", "appdb", "gpadmin", "secret", "disable", "tibridge", "UTC")
	if err != nil {
		t.Fatalf("ConnConfig: %v", err)
	}
	if cfg.Host != "gp.coord" || cfg.Port != 5432 {
		t.Fatalf("host = %s:%d", cfg.Host, cfg.Port)
	}
	if cfg.Database != "appdb" || cfg.User != "gpadmin" || cfg.Password != "secret" {
		t.Fatalf("credentials = %q %q %q", cfg.Database, cfg.User, cfg.Password)
	}
	// Greenplum 6 is PostgreSQL 9.4 and rejects unknown startup parameters, so
	// the parameter must be removed from the startup set.
	if _, ok := cfg.RuntimeParams["idle_in_transaction_session_timeout"]; ok {
		t.Fatal("Greenplum must not send idle_in_transaction_session_timeout at startup")
	}
	if cfg.RuntimeParams["application_name"] != "tibridge" || cfg.RuntimeParams["TimeZone"] != "UTC" {
		t.Fatalf("runtime params = %v", cfg.RuntimeParams)
	}
	if cfg.AfterConnect == nil {
		t.Fatal("AfterConnect must be installed")
	}

	if _, err := ConnConfig("no-port", "appdb", "u", "p", "disable", "a", "UTC"); err == nil {
		t.Fatal("an address without a port must fail")
	}
	if _, err := ConnConfig("host:5432", "appdb", "u", "p", "not-a-mode", "a", "UTC"); err == nil {
		t.Fatal("an invalid sslmode must fail")
	}
}

func TestSegmentConfigs(t *testing.T) {
	t.Parallel()

	coordinator, err := ConnConfig("gp.coord:5432", "appdb", "gpadmin", "secret", "disable", "tibridge", "UTC")
	if err != nil {
		t.Fatalf("ConnConfig: %v", err)
	}
	segments := []Segment{
		{Content: 0, Host: "seg0", Port: 6000},
		{Content: 1, Host: "seg1", Port: 6001},
	}

	cfgs := SegmentConfigs(coordinator, Version{Major: 6, Minor: 5, Patch: 0}, segments)
	if len(cfgs) != 2 {
		t.Fatalf("segment configs = %d, want 2", len(cfgs))
	}
	for _, s := range segments {
		cfg := cfgs[s.Content]
		if cfg == nil {
			t.Fatalf("missing config for content %d", s.Content)
		}
		if cfg.Host != s.Host || cfg.Port != s.Port {
			t.Fatalf("segment %d points at %s:%d", s.Content, cfg.Host, cfg.Port)
		}
		if cfg.RuntimeParams["gp_session_role"] != "utility" {
			t.Fatalf("segment %d missing gp_session_role=utility: %v", s.Content, cfg.RuntimeParams)
		}
		if _, ok := cfg.RuntimeParams["gp_role"]; ok {
			t.Fatalf("Greenplum 6 must not set gp_role")
		}
	}
	// The coordinator config must not be retargeted by segment copies.
	if coordinator.Host != "gp.coord" || coordinator.Port != 5432 {
		t.Fatalf("coordinator was mutated: %s:%d", coordinator.Host, coordinator.Port)
	}
	if _, ok := coordinator.RuntimeParams["gp_session_role"]; ok {
		t.Fatal("coordinator was given a segment role")
	}

	cfgs7 := SegmentConfigs(coordinator, Version{Major: 7, Minor: 0, Patch: 0}, segments)
	if cfgs7[0].RuntimeParams["gp_role"] != "utility" {
		t.Fatalf("Greenplum 7 segment missing gp_role: %v", cfgs7[0].RuntimeParams)
	}
	if _, ok := cfgs7[0].RuntimeParams["gp_session_role"]; ok {
		t.Fatal("Greenplum 7 must not set gp_session_role")
	}
}
