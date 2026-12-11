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

package snapshotstatus

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStamp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   time.Time
		want string
	}{
		{name: "zero time is empty", in: time.Time{}, want: ""},
		{
			name: "utc is preserved",
			in:   time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
			want: "2026-01-02T03:04:05Z",
		},
		{
			name: "sub-second precision is kept",
			in:   time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC),
			want: "2026-01-02T03:04:05.123456789Z",
		},
		{
			name: "non-utc location is converted",
			in:   time.Date(2026, 1, 2, 11, 4, 5, 0, time.FixedZone("CST", 8*3600)),
			want: "2026-01-02T03:04:05Z",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Stamp(tt.in); got != tt.want {
				t.Fatalf("Stamp(%v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestLogStampsVersionRunIDAndRecordedAt(t *testing.T) {
	// Observe is a package-level hook, so this test cannot run in parallel.
	var seen []Status
	origObserve := Observe
	Observe = func(s Status) { seen = append(seen, s) }
	t.Cleanup(func() { Observe = origObserve })

	before := time.Now()
	Log(Status{Source: "watermark", Phase: PhaseCopying, Objects: 3, ObjectsDone: 1})
	after := time.Now()

	if len(seen) != 1 {
		t.Fatalf("Observe called %d times, want 1", len(seen))
	}
	got := seen[0]
	if got.Version != Version {
		t.Fatalf("Version = %d, want %d", got.Version, Version)
	}
	if got.RunID != RunID {
		t.Fatalf("RunID = %q, want %q", got.RunID, RunID)
	}
	if got.Source != "watermark" || got.Phase != PhaseCopying {
		t.Fatalf("payload was not preserved: %+v", got)
	}
	if got.RecordedAt == "" {
		t.Fatal("RecordedAt is empty")
	}
	recorded, err := time.Parse(time.RFC3339Nano, got.RecordedAt)
	if err != nil {
		t.Fatalf("RecordedAt %q is not RFC3339Nano: %v", got.RecordedAt, err)
	}
	if recorded.Before(before.Truncate(time.Microsecond)) || recorded.After(after.Add(time.Second)) {
		t.Fatalf("RecordedAt %v is not between %v and %v", recorded, before, after)
	}

	// The logged status must be marshalable as JSON with the status fields.
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("status does not marshal: %v", err)
	}
	if !strings.Contains(string(data), `"version":1`) {
		t.Fatalf("marshaled status misses version: %s", data)
	}
}

func TestLogWithoutObserver(t *testing.T) {
	origObserve := Observe
	Observe = nil
	t.Cleanup(func() { Observe = origObserve })

	// Must not panic with no observer installed.
	Log(Status{Source: "oracle logminer", Phase: PhaseDone})
}

func TestStatusJSONDefaults(t *testing.T) {
	t.Parallel()

	// Optional counters are omitted when zero so a console sees only live data.
	data, err := json.Marshal(Status{Source: "watermark", Phase: PhasePreparing})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, field := range []string{"prepare", "workers", "objects_streaming", "slowest", "copying", "resumed_from", "first_row_wait_seconds"} {
		if strings.Contains(string(data), `"`+field+`"`) {
			t.Fatalf("zero-value field %q should be omitted: %s", field, data)
		}
	}
}

func TestPhasesAndConstants(t *testing.T) {
	t.Parallel()

	if Message != "external source snapshot status" {
		t.Fatalf("Message = %q", Message)
	}
	if Version != 1 {
		t.Fatalf("Version = %d", Version)
	}
	if Interval != 15*time.Second {
		t.Fatalf("Interval = %v", Interval)
	}
	if PhasePreparing == PhaseCopying || PhaseCopying == PhaseDone || PhasePreparing == PhaseDone {
		t.Fatal("phases must be distinct")
	}
	if TopCopying != 10 {
		t.Fatalf("TopCopying = %d", TopCopying)
	}
}
