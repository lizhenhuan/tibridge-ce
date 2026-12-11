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

package oracledatafile

import (
	"encoding/binary"
	"strings"
	"testing"
)

func TestKindOfAndSupported(t *testing.T) {
	t.Parallel()

	tests := []struct {
		dataType  string
		kind      kind
		supported bool
		lob       bool
	}{
		{"NUMBER", kindNumber, true, false},
		{"number", kindNumber, true, false},
		{"FLOAT", kindNumber, true, false},
		{"DATE", kindDate, true, false},
		{"TIMESTAMP", kindTimestamp, true, false},
		{"TIMESTAMP(9)", kindTimestamp, true, false},
		{"BINARY_DOUBLE", kindBinaryDouble, true, false},
		{"BINARY_FLOAT", kindBinaryFloat, true, false},
		{"RAW", kindRaw, true, false},
		{"CHAR", kindText, true, false},
		{"VARCHAR2", kindText, true, false},
		{"LONG", kindText, true, false},
		{"NCHAR", kindNText, true, false},
		{"NVARCHAR2", kindNText, true, false},
		{"CLOB", kindCLOB, true, true},
		{"NCLOB", kindNCLOB, true, true},
		{"BLOB", kindBLOB, true, true},
		{"TIMESTAMP WITH TIME ZONE", kindTimestampTZ, true, false},
		{"TIMESTAMP(6) WITH TIME ZONE", kindTimestampTZ, true, false},
		{"TIMESTAMP WITH LOCAL TIME ZONE", kindTimestampLTZ, true, false},
		{"ROWID", kindRowID, true, false},
		{"XMLTYPE", kindXMLType, true, true},
		{"BFILE", kindBFILE, true, true},
		{"UROWID", kindUROWID, true, true},
		{"INTERVAL DAY TO SECOND", 0, false, false},
		{"OBJECT", 0, false, false},
		{"", 0, false, false},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.dataType, func(t *testing.T) {
			t.Parallel()
			got := kindOf(tt.dataType)
			if got != tt.kind {
				t.Fatalf("kindOf(%q) = %d, want %d", tt.dataType, got, tt.kind)
			}
			if Supported(tt.dataType) != tt.supported {
				t.Fatalf("Supported(%q) = %v, want %v", tt.dataType, !tt.supported, tt.supported)
			}
			if IsLOB(tt.dataType) != tt.lob {
				t.Fatalf("IsLOB(%q) = %v, want %v", tt.dataType, !tt.lob, tt.lob)
			}
		})
	}
}

func TestRIDAddress(t *testing.T) {
	t.Parallel()

	r := RID{DBA: 1<<22 | 2, Slot: 7}
	if r.File() != 1 {
		t.Fatalf("File = %d, want 1", r.File())
	}
	if r.Block() != 2 {
		t.Fatalf("Block = %d, want 2", r.Block())
	}
	if got := r.String(); got != "1.2.7" {
		t.Fatalf("String = %q, want %q", got, "1.2.7")
	}

	// The relative file number takes the top 10 bits; the block the low 22.
	big := RID{DBA: 0x3fffff<<10 | 0x3fffff}
	if big.File() != 0x3fffff>>12 { // 22 bits lost to the shift, so top bits remain
		t.Fatalf("File = %d", big.File())
	}
	if big.Block() != 0x3fffff {
		t.Fatalf("Block = %d", big.Block())
	}
}

func TestRIDLess(t *testing.T) {
	t.Parallel()

	a := RID{DBA: 1, Slot: 1}
	b := RID{DBA: 1, Slot: 2}
	c := RID{DBA: 2, Slot: 0}
	if !a.less(b) || b.less(a) {
		t.Fatal("slot order is wrong")
	}
	if !a.less(c) || !b.less(c) || c.less(a) {
		t.Fatal("dba order is wrong")
	}
	if a.less(a) {
		t.Fatal("a RID is not less than itself")
	}
}

func TestROWID(t *testing.T) {
	t.Parallel()

	if got := ROWID(0, RID{}); got != strings.Repeat("A", 18) {
		t.Fatalf("zero ROWID = %q, want 18 As", got)
	}
	if got := len(ROWID(123, RID{DBA: 5, Slot: 9})); got != 18 {
		t.Fatalf("ROWID length = %d, want 18", got)
	}
	// Digits are base 64: 62 maps to '+', 63 to '/'.
	if got := ROWID(62, RID{}); !strings.HasPrefix(got, "AAAAA+") {
		t.Fatalf("ROWID(62) = %q, want a trailing plus in the object digits", got)
	}
	// The last three digits are the slot.
	if got := ROWID(0, RID{Slot: 62}); !strings.HasSuffix(got, "AA+") {
		t.Fatalf("ROWID slot 62 = %q, want a trailing plus", got)
	}

	p := Pending{Objd: 0, RID: RID{Slot: 1}}
	if got := p.ROWID(); got != ROWID(0, RID{Slot: 1}) {
		t.Fatalf("Pending.ROWID = %q", got)
	}
}

func TestITLCommitted(t *testing.T) {
	t.Parallel()

	tests := []struct {
		flag uint16
		want bool
	}{
		{0x8000, true},  // C
		{0x2000, true},  // U
		{0xa000, true},  // C and U
		{0x4000, false}, // B
		{0x1000, false}, // T
		{0, false},
	}
	for _, tt := range tests {
		if got := (itl{flag: tt.flag}).committed(); got != tt.want {
			t.Fatalf("itl{flag:%#04x}.committed() = %v, want %v", tt.flag, got, tt.want)
		}
	}
}

func TestVerifyBlock(t *testing.T) {
	t.Parallel()

	block := make([]byte, 2048)
	if err := VerifyBlock(block); err != nil {
		t.Fatalf("unformatted block must pass: %v", err)
	}

	block[0] = typeData
	binary.LittleEndian.PutUint32(block[8:], 0)
	block[14] = 0
	tail := uint32(block[0])<<8 | uint32(block[14])
	binary.LittleEndian.PutUint32(block[len(block)-4:], tail)
	if err := VerifyBlock(block); err != nil {
		t.Fatalf("consistent block must pass: %v", err)
	}

	// A block whose tail does not match its header is fractured.
	binary.LittleEndian.PutUint32(block[len(block)-4:], 0xdeadbeef)
	if err := VerifyBlock(block); err == nil {
		t.Fatal("fractured block must fail")
	}
}

func TestParseHeader(t *testing.T) {
	t.Parallel()

	const blockSize = 2048
	head := make([]byte, 2*blockSize)
	binary.LittleEndian.PutUint32(head[20:], blockSize)

	h := head[blockSize:]
	h[0] = typeHeader
	h[15] = 0 // no checksum

	// relative file number in the top 10 bits of the block address
	binary.LittleEndian.PutUint32(h[4:], 3<<22)
	// checkpoint SCN: base at 484, wrap at 488
	binary.LittleEndian.PutUint32(h[484:], 0x11223344)
	binary.LittleEndian.PutUint16(h[488:], 0x0007)
	// fuzzy SCN: base at 384, wrap at 388
	binary.LittleEndian.PutUint32(h[384:], 0x55667788)
	binary.LittleEndian.PutUint16(h[388:], 0x0002)
	// timestamp 2026-12-11 15:43:00
	binary.LittleEndian.PutUint32(h[492:], 1251733380)

	// tail = le32(b[8:]) << 16 | b[0] << 8 | b[14]
	tail := binary.LittleEndian.Uint32(h[8:])<<16 | uint32(h[0])<<8 | uint32(h[14])
	binary.LittleEndian.PutUint32(h[len(h)-4:], tail)

	got, err := ParseHeader(head)
	if err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	if got.BlockSize != blockSize {
		t.Fatalf("BlockSize = %d", got.BlockSize)
	}
	if got.Rfile != 3 {
		t.Fatalf("Rfile = %d, want 3", got.Rfile)
	}
	if want := uint64(7)<<32 | 0x11223344; got.CheckpointSCN != want {
		t.Fatalf("CheckpointSCN = %#x, want %#x", got.CheckpointSCN, want)
	}
	if want := uint64(2)<<32 | 0x55667788; got.FuzzySCN != want {
		t.Fatalf("FuzzySCN = %#x, want %#x", got.FuzzySCN, want)
	}
	if got.CheckpointTime != "2026-12-11 15:43:00" {
		t.Fatalf("CheckpointTime = %q", got.CheckpointTime)
	}
}

func TestParseHeaderRejectsBadInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		head []byte
	}{
		{name: "too short", head: make([]byte, 16)},
		{name: "bad block size", head: func() []byte { b := make([]byte, 4096); binary.LittleEndian.PutUint32(b[20:], 1000); return b }()},
		{name: "less than two blocks", head: func() []byte { b := make([]byte, 32); binary.LittleEndian.PutUint32(b[20:], 2048); return b }()},
		{name: "wrong block type", head: func() []byte {
			b := make([]byte, 4096)
			binary.LittleEndian.PutUint32(b[20:], 2048)
			return b // block 1 has type 0
		}()},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseHeader(tt.head); err == nil {
				t.Fatal("ParseHeader accepted invalid input")
			}
		})
	}
}
