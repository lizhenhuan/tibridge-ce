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

package oracleogg

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pingcap/ticdc/pkg/externalsource"
)

func TestParseFeedSequence(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		prefix  string
		file    string
		want    uint64
		wantErr bool
	}{
		{name: "six digits", prefix: "gg", file: "gg000123", want: 123},
		{name: "twelve digits", prefix: "gg", file: "gg000000000042", want: 42},
		{name: "leading zeros", prefix: "", file: "000001", want: 1},
		{name: "zero", prefix: "gg", file: "gg000000", want: 0},
		{name: "five digits", prefix: "gg", file: "gg00012", wantErr: true},
		{name: "thirteen digits", prefix: "gg", file: "gg0000000000001", wantErr: true},
		{name: "wrong prefix", prefix: "gg", file: "xx000123", wantErr: true},
		{name: "non digit", prefix: "gg", file: "gg00012a", wantErr: true},
		{name: "sign", prefix: "gg", file: "gg+00123", wantErr: true},
		{name: "letters only", prefix: "gg", file: "ggabcdef", wantErr: true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseFeedSequence(tt.prefix, tt.file)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseFeedSequence(%q,%q) = %d, want error", tt.prefix, tt.file, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseFeedSequence(%q,%q): %v", tt.prefix, tt.file, err)
			}
			if got != tt.want {
				t.Fatalf("ParseFeedSequence(%q,%q) = %d, want %d", tt.prefix, tt.file, got, tt.want)
			}
		})
	}
}

func TestCommitSeq(t *testing.T) {
	t.Parallel()

	got, err := CommitSeq("gg", feedPosition{File: "gg000007", Offset: 99})
	if err != nil {
		t.Fatalf("CommitSeq: %v", err)
	}
	if want := uint64(7)<<offsetBits | 99; got != want {
		t.Fatalf("CommitSeq = %d, want %d", got, want)
	}

	// Offsets are 40 bits: the maximum is accepted, one more is rejected.
	if _, err := CommitSeq("gg", feedPosition{File: "gg000001", Offset: int64(maxOffset)}); err != nil {
		t.Fatalf("max offset rejected: %v", err)
	}
	if _, err := CommitSeq("gg", feedPosition{File: "gg000001", Offset: int64(maxOffset) + 1}); err == nil {
		t.Fatal("offset above 40 bits must be rejected")
	}
	if _, err := CommitSeq("gg", feedPosition{File: "gg000001", Offset: -1}); err == nil {
		t.Fatal("negative offset must be rejected")
	}

	// The maximum sequence is accepted; a longer one is rejected.
	if _, err := CommitSeq("gg", feedPosition{File: "gg8388607", Offset: 0}); err != nil {
		t.Fatalf("max sequence rejected: %v", err)
	}
	if _, err := CommitSeq("gg", feedPosition{File: "gg8388608", Offset: 0}); err == nil {
		t.Fatal("sequence above 23 bits must be rejected")
	}
}

func TestConvertTransaction(t *testing.T) {
	t.Parallel()

	tx := Transaction{
		Timestamp: "2026-12-11T15:00:00Z",
		CommitSCN: "123456789",
		Mutations: []Mutation{
			{
				SourceTable: "APP.T1",
				Operation:   OpInsert,
				After:       []Column{{Name: "ID", Value: "1", Key: true}},
			},
			{
				SourceTable: "APP.T1",
				Operation:   OpUpdate,
				Before:      []Column{{Name: "ID", Value: "1", Key: true}, {Name: "N", Value: "old"}},
				After:       []Column{{Name: "ID", Value: "1", Key: true}, {Name: "N", Value: "new"}},
			},
			{
				SourceTable: "APP.T2",
				Operation:   OpDelete,
				Before:      []Column{{Name: "ID", Value: "9", Key: true, Null: true}},
			},
		},
	}
	pos := feedPosition{File: "gg000005", Offset: 4096}
	got, err := ConvertTransaction("gg", tx, pos)
	if err != nil {
		t.Fatalf("ConvertTransaction: %v", err)
	}
	if want := uint64(5)<<offsetBits | 4096; got.CommitSeq != want {
		t.Fatalf("CommitSeq = %d, want %d", got.CommitSeq, want)
	}
	if got.Position != (externalsource.Position{File: "gg000005", Offset: 4096}) {
		t.Fatalf("Position = %+v", got.Position)
	}
	if got.SourceCommitID != "123456789" || got.CommitTime != tx.Timestamp {
		t.Fatalf("audit fields were not copied: %+v", got)
	}
	if len(got.Rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(got.Rows))
	}
	if got.Rows[0].Op != externalsource.OpInsert || got.Rows[0].Before != nil {
		t.Fatalf("insert row = %+v", got.Rows[0])
	}
	if got.Rows[1].Op != externalsource.OpUpdate || len(got.Rows[1].Before) != 2 || len(got.Rows[1].After) != 2 {
		t.Fatalf("update row = %+v", got.Rows[1])
	}
	if got.Rows[2].Op != externalsource.OpDelete || len(got.Rows[2].After) != 0 {
		t.Fatalf("delete row = %+v", got.Rows[2])
	}
	if c := got.Rows[2].Before[0]; c.Name != "ID" || c.Value != "9" || !c.Key || !c.Null {
		t.Fatalf("column mapping lost fields: %+v", c)
	}
}

func TestConvertTransactionRejectsUnsupportedOperation(t *testing.T) {
	t.Parallel()

	tx := Transaction{Mutations: []Mutation{{
		SourceTable: "APP.T1",
		Operation:   Operation("truncate"),
		After:       []Column{{Name: "ID", Value: "1"}},
	}}}
	if _, err := ConvertTransaction("gg", tx, feedPosition{File: "gg000001"}); err == nil {
		t.Fatal("unsupported operation must fail conversion")
	}
}

func TestConvertTransactionRejectsBadPosition(t *testing.T) {
	t.Parallel()

	if _, err := ConvertTransaction("gg", Transaction{}, feedPosition{File: "bad"}); err == nil {
		t.Fatal("bad position must fail conversion")
	}
}

func TestConvertTransactionNoMutations(t *testing.T) {
	t.Parallel()

	got, err := ConvertTransaction("gg", Transaction{}, feedPosition{File: "gg000001"})
	if err != nil {
		t.Fatalf("ConvertTransaction: %v", err)
	}
	if len(got.Rows) != 0 {
		t.Fatalf("rows = %d, want 0", len(got.Rows))
	}
}

func TestCheckCursorFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfg := FeedConfig{Directory: dir, Prefix: "gg"}

	// An unset position is never checked.
	if err := checkCursorFile(cfg, externalsource.Position{}); err != nil {
		t.Fatalf("zero position: %v", err)
	}

	// The file name must match the feed prefix.
	if err := checkCursorFile(cfg, externalsource.Position{File: "xx000001"}); err == nil {
		t.Fatal("foreign file name must be rejected")
	}

	// A purged checkpoint file is an error.
	if err := checkCursorFile(cfg, externalsource.Position{File: "gg000001"}); err == nil {
		t.Fatal("missing checkpoint file must be rejected")
	}

	// A file shorter than the checkpoint offset was truncated.
	if err := os.WriteFile(filepath.Join(dir, "gg000001"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkCursorFile(cfg, externalsource.Position{File: "gg000001", Offset: 4}); err == nil {
		t.Fatal("truncated checkpoint file must be rejected")
	}
	if err := checkCursorFile(cfg, externalsource.Position{File: "gg000001", Offset: 3}); err != nil {
		t.Fatalf("readable checkpoint file: %v", err)
	}
}
