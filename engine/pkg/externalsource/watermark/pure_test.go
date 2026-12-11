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

package watermark

import (
	"testing"
	"time"

	"github.com/pingcap/ticdc/pkg/externalsource"
)

func TestFormatMarkTime(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 11, 15, 4, 5, 123456789, time.UTC)
	tests := []struct {
		digits int
		want   string
	}{
		{-1, "2026-12-11 15:04:05"},
		{0, "2026-12-11 15:04:05"},
		{3, "2026-12-11 15:04:05.123"},
		{6, "2026-12-11 15:04:05.123456"},
		{9, "2026-12-11 15:04:05.123456789"},
		{12, "2026-12-11 15:04:05.123456789"}, // clamped to nanoseconds
	}
	for _, tt := range tests {
		if got := FormatMarkTime(at, tt.digits); got != tt.want {
			t.Fatalf("FormatMarkTime(digits=%d) = %q, want %q", tt.digits, got, tt.want)
		}
	}
}

func TestMarkAfterTime(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a, b string
		want bool
		err  bool
	}{
		{"later", "2026-01-02 03:04:06", "2026-01-02 03:04:05", true, false},
		{"earlier", "2026-01-02 03:04:04", "2026-01-02 03:04:05", false, false},
		{"equal", "2026-01-02 03:04:05", "2026-01-02 03:04:05", false, false},
		{"fraction later", "2026-01-02 03:04:05.500", "2026-01-02 03:04:05.499", true, false},
		{"empty b is before everything", "2026-01-02 03:04:05", "", true, false},
		{"both empty", "", "", false, false},
		{"empty a is before everything", "", "2026-01-02 03:04:05", false, false},
		{"trims spaces", " 2026-01-02 03:04:06 ", "2026-01-02 03:04:05", true, false},
		{"invalid a", "not a time", "2026-01-02 03:04:05", false, true},
		{"invalid b", "2026-01-02 03:04:05", "not a time", false, true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := MarkAfter(MarkTime, tt.a, tt.b)
			if (err != nil) != tt.err || got != tt.want {
				t.Fatalf("MarkAfter(%q,%q) = (%v,%v), want (%v,err=%v)", tt.a, tt.b, got, err, tt.want, tt.err)
			}
		})
	}
}

func TestMarkAfterNumber(t *testing.T) {
	t.Parallel()

	tests := []struct {
		a, b string
		want bool
		err  bool
	}{
		{"10", "9", true, false},
		{"9", "10", false, false},
		{"10.0", "10", false, false},
		{"9.5", "9.5", false, false},
		{"-1", "-2", true, false},
		{"x", "1", false, true},
		{"1", "x", false, true},
		{"", "1", false, false},
		{"1", "", true, false},
	}
	for _, tt := range tests {
		got, err := MarkAfter(MarkNumber, tt.a, tt.b)
		if (err != nil) != tt.err || got != tt.want {
			t.Fatalf("MarkAfter(number,%q,%q) = (%v,%v), want (%v,err=%v)", tt.a, tt.b, got, err, tt.want, tt.err)
		}
	}
}

func TestStrategyString(t *testing.T) {
	t.Parallel()

	if got := (Strategy{Kind: KindTimestamp, Column: "UPDATED_AT"}).String(); got != "timestamp(UPDATED_AT)" {
		t.Fatalf("Strategy.String = %q", got)
	}
	if got := (Strategy{Kind: KindFull}).String(); got != "full" {
		t.Fatalf("Strategy.String = %q", got)
	}
}

func watermarkTable() *Table {
	return &Table{
		Source: "db.t",
		Columns: []Column{
			{Name: "ID", Type: "bigint", Mark: MarkNumber},
			{Name: "NAME", Type: "varchar", Mark: MarkOther},
			{Name: "UPDATED_AT", Type: "datetime", Mark: MarkTime},
			{Name: "CREATED_AT", Type: "datetime", Mark: MarkTime},
			{Name: "RV", Type: "rowversion", Mark: MarkRowVersion},
		},
		Key: []string{"ID"},
	}
}

func TestResolveConfigured(t *testing.T) {
	t.Parallel()

	tbl := watermarkTable()
	steps := []struct {
		name       string
		configured string
		rows       int64
		fullMax    int64
		wantKind   Kind
		wantType   MarkType
		wantCol    string
		wantErr    bool
	}{
		{"configured time", "UPDATED_AT", 0, 0, KindTimestamp, MarkTime, "UPDATED_AT", false},
		{"configured time case-insensitive", "updated_at", 0, 0, KindTimestamp, MarkTime, "UPDATED_AT", false},
		{"configured number", "ID", 0, 0, KindIdentity, MarkNumber, "ID", false},
		{"configured rowversion", "RV", 0, 0, KindTimestamp, MarkRowVersion, "RV", false},
		{"unknown column", "MISSING", 0, 0, "", 0, "", true},
		{"wrong type", "NAME", 0, 0, "", 0, "", true},
	}
	for _, tt := range steps {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Resolve(tbl, tt.configured, tt.rows, tt.fullMax)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Resolve error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if got.Kind != tt.wantKind || got.Type != tt.wantType || got.Column != tt.wantCol {
				t.Fatalf("Resolve = %+v, want kind=%s type=%d col=%s", got, tt.wantKind, tt.wantType, tt.wantCol)
			}
		})
	}
}

func TestResolveConfiguredHiddenVersion(t *testing.T) {
	t.Parallel()

	tbl := watermarkTable()
	tbl.Version = "ORA_ROWSCN"
	got, err := Resolve(tbl, "ora_rowscn", 0, 1000)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got.Kind != KindTimestamp || got.Type != MarkVersion || got.Column != "ORA_ROWSCN" {
		t.Fatalf("Resolve = %+v", got)
	}
}

func TestResolveAutomatically(t *testing.T) {
	t.Parallel()

	at := func(edit func(*Table)) *Table {
		tbl := watermarkTable()
		edit(tbl)
		return tbl
	}

	tests := []struct {
		name     string
		table    *Table
		rows     int64
		fullMax  int64
		wantKind Kind
		wantCol  string
		wantType MarkType
	}{
		{
			name:     "rowversion wins",
			table:    at(func(*Table) {}),
			rows:     10,
			fullMax:  1000,
			wantKind: KindTimestamp,
			wantCol:  "RV",
			wantType: MarkRowVersion,
		},
		{
			name: "last modified hint",
			table: at(func(t *Table) {
				t.Columns = []Column{{Name: "updated_at", Mark: MarkTime}, {Name: "ID", Mark: MarkNumber}}
			}),
			rows:     10,
			fullMax:  1000,
			wantKind: KindTimestamp,
			wantCol:  "updated_at",
			wantType: MarkTime,
		},
		{
			name: "hidden version of a large table",
			table: at(func(t *Table) {
				t.Columns = []Column{{Name: "NAME", Mark: MarkOther}}
				t.Version = "ORA_ROWSCN"
			}),
			rows:     5000,
			fullMax:  1000,
			wantKind: KindTimestamp,
			wantCol:  "ORA_ROWSCN",
			wantType: MarkVersion,
		},
		{
			name: "hidden version of a table of unknown size",
			table: at(func(t *Table) {
				t.Columns = []Column{{Name: "NAME", Mark: MarkOther}}
				t.Version = "ORA_ROWSCN"
			}),
			rows:     -1,
			fullMax:  1000,
			wantKind: KindTimestamp,
			wantCol:  "ORA_ROWSCN",
			wantType: MarkVersion,
		},
		{
			name: "creation time hint on a small table",
			table: at(func(t *Table) {
				t.Columns = []Column{{Name: "CREATED_AT", Mark: MarkTime}, {Name: "NAME", Mark: MarkOther}}
				t.Version = "ORA_ROWSCN"
			}),
			rows:     10,
			fullMax:  1000,
			wantKind: KindIdentity,
			wantCol:  "CREATED_AT",
			wantType: MarkTime,
		},
		{
			name: "single numeric key",
			table: at(func(t *Table) {
				t.Columns = []Column{{Name: "ID", Mark: MarkNumber}, {Name: "NAME", Mark: MarkOther}}
			}),
			rows:     10,
			fullMax:  1000,
			wantKind: KindIdentity,
			wantCol:  "ID",
			wantType: MarkNumber,
		},
		{
			name: "small table read whole",
			table: at(func(t *Table) {
				t.Columns = []Column{{Name: "NAME", Mark: MarkOther}}
				t.Key = []string{"NAME"}
			}),
			rows:     10,
			fullMax:  1000,
			wantKind: KindFull,
		},
		{
			name: "unknown size without a watermark",
			table: at(func(t *Table) {
				t.Columns = []Column{{Name: "NAME", Mark: MarkOther}}
				t.Key = []string{"NAME"}
			}),
			rows:     -1,
			fullMax:  1000,
			wantKind: KindNone,
		},
		{
			name: "too large for a whole read",
			table: at(func(t *Table) {
				t.Columns = []Column{{Name: "NAME", Mark: MarkOther}}
				t.Key = []string{"NAME"}
			}),
			rows:     5000,
			fullMax:  1000,
			wantKind: KindNone,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Resolve(tt.table, "", tt.rows, tt.fullMax)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if got.Kind != tt.wantKind || got.Column != tt.wantCol || got.Type != tt.wantType {
				t.Fatalf("Resolve = %+v, want kind=%s col=%s type=%d", got, tt.wantKind, tt.wantCol, tt.wantType)
			}
			if got.Reason == "" {
				t.Fatal("Resolve must explain the choice")
			}
		})
	}
}

func TestMarked(t *testing.T) {
	t.Parallel()

	if !marked(Strategy{Kind: KindTimestamp}) || !marked(Strategy{Kind: KindIdentity}) {
		t.Fatal("timestamp and identity strategies are marked")
	}
	if marked(Strategy{Kind: KindFull}) || marked(Strategy{Kind: KindNone}) {
		t.Fatal("full and none strategies have no watermark")
	}
}

func TestLater(t *testing.T) {
	t.Parallel()

	c := &Captured{Strategy: Strategy{Type: MarkTime}}
	got, err := Later(c, "2026-01-02 03:04:05", "2026-01-02 03:04:06")
	if err != nil || got != "2026-01-02 03:04:06" {
		t.Fatalf("Later = (%q,%v)", got, err)
	}
	got, err = Later(c, "2026-01-02 03:04:06", "2026-01-02 03:04:05")
	if err != nil || got != "2026-01-02 03:04:06" {
		t.Fatalf("Later = (%q,%v)", got, err)
	}
	got, err = Later(c, "", "2026-01-02 03:04:05")
	if err != nil || got != "2026-01-02 03:04:05" {
		t.Fatalf("Later = (%q,%v)", got, err)
	}
	if _, err := Later(c, "bad", "2026-01-02 03:04:05"); err == nil {
		t.Fatal("invalid watermark must return an error")
	}
}

func TestPositions(t *testing.T) {
	t.Parallel()

	if SnapshotPosition() != (externalsource.Position{File: "wm-snapshot"}) {
		t.Fatalf("SnapshotPosition = %+v", SnapshotPosition())
	}
	if StreamPosition() != (externalsource.Position{File: "wm"}) {
		t.Fatalf("StreamPosition = %+v", StreamPosition())
	}

	tests := []struct {
		position externalsource.Position
		want     bool
	}{
		{externalsource.Position{File: "wm"}, true},
		{externalsource.Position{File: "wm-snapshot"}, true},
		{externalsource.Position{File: "wm-snapshot/objects:x"}, true},
		{externalsource.Position{File: "other"}, false},
		{externalsource.Position{}, false},
	}
	for _, tt := range tests {
		if got := IsPosition(tt.position); got != tt.want {
			t.Fatalf("IsPosition(%+v) = %v, want %v", tt.position, got, tt.want)
		}
	}
}

func TestResumesTablesOf(t *testing.T) {
	t.Parallel()

	if !ResumesTablesOf(externalsource.Position{File: "wm-snapshot"}, "digest") {
		t.Fatal("a new snapshot resumes any tables")
	}
	if ResumesTablesOf(externalsource.Position{File: "wm"}, "digest") {
		t.Fatal("a stream position is not a snapshot")
	}
	if !ResumesTablesOf(externalsource.Position{File: "wm-snapshot/objects:digest.3"}, "digest") {
		t.Fatal("a matching objects digest must resume")
	}
	if ResumesTablesOf(externalsource.Position{File: "wm-snapshot/objects:other.3"}, "digest") {
		t.Fatal("a different digest must not resume")
	}
}

func TestIsReconcile(t *testing.T) {
	t.Parallel()

	if !IsReconcile("wm-r-5") {
		t.Fatal("reconcile commit IDs start with wm-r-")
	}
	if IsReconcile("wm-5") || IsReconcile("") {
		t.Fatal("ordinary commit IDs are not reconciles")
	}
}
