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

package tablediff

import (
	"errors"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pingcap/tidb/pkg/parser/mysql"
)

func bigInt(s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		panic("bad test integer " + s)
	}
	return v
}

func TestParseScope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		scope  string
		scan   Scan
		recent bool
		err    bool
	}{
		{"full", ScanRows, false, false},
		{"keys", ScanKeys, false, false},
		{"recent", ScanNone, true, false},
		{"keys,recent", ScanKeys, true, false},
		{"full,recent", ScanRows, true, false},
		{" keys , recent ", ScanKeys, true, false},
		// full wins over keys regardless of order.
		{"keys,full", ScanRows, false, false},
		{"full,keys", ScanRows, false, false},
		{"", ScanNone, false, true},
		{"bad", ScanNone, false, true},
		{"keys,", ScanNone, false, true},
		{"full,everything", ScanNone, false, true},
	}
	for _, tt := range tests {
		scan, recent, err := ParseScope(tt.scope)
		if tt.err {
			if err == nil {
				t.Fatalf("ParseScope(%q) = (%v,%v), want error", tt.scope, scan, recent)
			}
			continue
		}
		if err != nil || scan != tt.scan || recent != tt.recent {
			t.Fatalf("ParseScope(%q) = (%v,%v,%v), want (%v,%v,nil)",
				tt.scope, scan, recent, err, tt.scan, tt.recent)
		}
	}
}

func TestKeyRangeWhere(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		lo   *big.Int
		hi   *big.Int
		want string
	}{
		{"open", nil, nil, ""},
		{"lo only", bigInt("1"), nil, " WHERE k >= 1"},
		{"hi only", nil, bigInt("10"), " WHERE k < 10"},
		{"both", bigInt("-5"), bigInt("0"), " WHERE k >= -5 AND k < 0"},
	}
	for _, tt := range tests {
		if got := KeyRangeWhere("k", tt.lo, tt.hi); got != tt.want {
			t.Fatalf("%s: KeyRangeWhere = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestTiDBKeyNumeric(t *testing.T) {
	t.Parallel()

	for _, tp := range []byte{
		mysql.TypeTiny, mysql.TypeShort, mysql.TypeInt24,
		mysql.TypeLong, mysql.TypeLonglong, mysql.TypeNewDecimal,
	} {
		if !TiDBKeyNumeric(tp) {
			t.Fatalf("type %d must be summable", tp)
		}
	}
	for _, tp := range []byte{
		mysql.TypeFloat, mysql.TypeDouble, mysql.TypeString,
		mysql.TypeVarchar, mysql.TypeDatetime, mysql.TypeBit,
	} {
		if TiDBKeyNumeric(tp) {
			t.Fatalf("type %d must not be summable", tp)
		}
	}
}

func TestKeyRanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		bounds    []string
		wantBase  string
		wantWidth string
		wantLast  string
		found     bool
		err       bool
	}{
		{name: "no bounds", bounds: []string{"", ""}, found: false},
		{name: "single value", bounds: []string{"5"}, wantBase: "5", wantWidth: "1", wantLast: "5", found: true},
		{name: "integral span", bounds: []string{"1", "10"}, wantBase: "1", wantWidth: "1", wantLast: "10", found: true},
		{name: "fractions floor", bounds: []string{"1.5", "9.9"}, wantBase: "1", wantWidth: "1", wantLast: "9", found: true},
		{name: "negative fractions floor", bounds: []string{"-1.5"}, wantBase: "-2", wantWidth: "1", wantLast: "-2", found: true},
		{name: "wide span", bounds: []string{"0", "100000"}, wantBase: "0", wantWidth: "25", wantLast: "100000", found: true},
		{name: "invalid", bounds: []string{"abc"}, err: true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base, width, last, found, err := KeyRanges(tt.bounds...)
			if tt.err {
				if err == nil {
					t.Fatal("KeyRanges accepted an invalid bound")
				}
				return
			}
			if err != nil {
				t.Fatalf("KeyRanges: %v", err)
			}
			if found != tt.found {
				t.Fatalf("found = %v, want %v", found, tt.found)
			}
			if !found {
				return
			}
			if base.String() != tt.wantBase || width.String() != tt.wantWidth || last.String() != tt.wantLast {
				t.Fatalf("KeyRanges = (%s,%s,%s), want (%s,%s,%s)",
					base, width, last, tt.wantBase, tt.wantWidth, tt.wantLast)
			}
		})
	}
}

func TestSameKeySum(t *testing.T) {
	t.Parallel()

	a := KeySum{Bucket: 1, Rows: 3, Sum: "10", Mix: "20"}
	if !SameKeySum(a, KeySum{Bucket: 9, Rows: 3, Sum: "10.0", Mix: "20.00"}) {
		t.Fatal("equal sums in different decimal notations must compare equal")
	}
	if SameKeySum(a, KeySum{Rows: 4, Sum: "10", Mix: "20"}) {
		t.Fatal("different row counts must differ")
	}
	if SameKeySum(a, KeySum{Rows: 3, Sum: "11", Mix: "20"}) {
		t.Fatal("different sums must differ")
	}
	if SameKeySum(a, KeySum{Rows: 3, Sum: "10", Mix: "21"}) {
		t.Fatal("different mixed sums must differ")
	}
	if SameKeySum(a, KeySum{Rows: 3, Sum: "bad", Mix: "20"}) {
		t.Fatal("invalid decimals must differ")
	}
}

func TestDifferingRanges(t *testing.T) {
	t.Parallel()

	base, width, end := bigInt("0"), bigInt("10"), bigInt("100")
	src := []KeySum{
		{Bucket: 0, Rows: 5, Sum: "5", Mix: "50"},   // equal
		{Bucket: 3, Rows: 4, Sum: "31", Mix: "310"}, // differs
		{Bucket: 5, Rows: 2, Sum: "52", Mix: "520"}, // only in src
	}
	dst := []KeySum{
		{Bucket: 0, Rows: 5, Sum: "5", Mix: "50"},
		{Bucket: 3, Rows: 7, Sum: "32", Mix: "320"},
		{Bucket: 8, Rows: 9, Sum: "89", Mix: "890"}, // only in dst
	}
	ranges, equalRows := DifferingRanges(src, dst, base, width, end, nil, nil)
	if equalRows != 5 {
		t.Fatalf("equalRows = %d, want 5", equalRows)
	}
	want := []KeyRange{
		{Lo: bigInt("30"), Hi: bigInt("40"), Rows: 7},
		{Lo: bigInt("50"), Hi: bigInt("60"), Rows: 2},
		{Lo: bigInt("80"), Hi: bigInt("90"), Rows: 9}, // only in dst
	}
	if len(ranges) != len(want) {
		t.Fatalf("ranges = %+v, want %+v", ranges, want)
	}
	for i := range want {
		if ranges[i].Rows != want[i].Rows || !reflect.DeepEqual(ranges[i].Lo, want[i].Lo) {
			t.Fatalf("range %d = %+v, want %+v", i, ranges[i], want[i])
		}
		if (ranges[i].Hi == nil) != (want[i].Hi == nil) ||
			ranges[i].Hi != nil && ranges[i].Hi.Cmp(want[i].Hi) != 0 {
			t.Fatalf("range %d hi = %v, want %v", i, ranges[i].Hi, want[i].Hi)
		}
	}
}

func TestDifferingRangesClipsFirstBucket(t *testing.T) {
	t.Parallel()

	// The first bucket starts at the base, which is replaced by the explicit
	// open lower bound when the caller has one.
	lower := bigInt("-3")
	ranges, _ := DifferingRanges(
		[]KeySum{{Bucket: 0, Rows: 1, Sum: "1", Mix: "1"}},
		nil, bigInt("0"), bigInt("10"), bigInt("100"), lower, nil,
	)
	if len(ranges) != 1 || ranges[0].Lo != lower {
		t.Fatalf("first range lower bound = %+v, want %v", ranges, lower)
	}
}

func TestSplitKeyRange(t *testing.T) {
	t.Parallel()

	lo, hi := bigInt("0"), bigInt("100")
	// A non-positive count keeps the range whole.
	if got := SplitKeyRange("0", "10", lo, hi, 0); len(got) != 1 || got[0].Lo != lo || got[0].Hi != hi {
		t.Fatalf("SplitKeyRange(n=0) = %+v", got)
	}
	// An invalid width keeps the range whole.
	if got := SplitKeyRange("0", "0", lo, hi, 4); len(got) != 1 {
		t.Fatalf("SplitKeyRange(width=0) = %+v", got)
	}

	// Splits are contiguous and cover the whole range.
	parts := SplitKeyRange("0", "10", nil, nil, 4)
	if len(parts) < 2 {
		t.Fatalf("SplitKeyRange produced %d parts", len(parts))
	}
	if parts[0].Lo != nil {
		t.Fatalf("first part lower bound = %v, want open", parts[0].Lo)
	}
	if parts[len(parts)-1].Hi != nil {
		t.Fatalf("last part upper bound = %v, want open", parts[len(parts)-1].Hi)
	}
	for i := 0; i+1 < len(parts); i++ {
		if parts[i].Hi == nil || parts[i+1].Lo == nil || parts[i].Hi.Cmp(parts[i+1].Lo) != 0 {
			t.Fatalf("parts are not contiguous at %d: %+v -> %+v", i, parts[i], parts[i+1])
		}
		if parts[i].Lo != nil && parts[i].Lo.Cmp(parts[i].Hi) >= 0 {
			t.Fatalf("part %d is not increasing: %+v", i, parts[i])
		}
	}

	// A small bounded range yields no split beyond its bounds.
	if got := SplitKeyRange("0", "1", bigInt("0"), bigInt("10"), 4); len(got) != 1 {
		t.Fatalf("bounded small range split into %+v", got)
	}
}

func TestSumRangesNoBounds(t *testing.T) {
	t.Parallel()

	ranges, equalRows, found, err := SumRanges("", "", "", "",
		func(string, string, *big.Int, *big.Int) ([]KeySum, []KeySum, error) {
			t.Fatal("sums must not be called without bounds")
			return nil, nil, nil
		})
	if err != nil {
		t.Fatalf("SumRanges: %v", err)
	}
	if found || ranges != nil || equalRows != 0 {
		t.Fatalf("empty bounds: ranges=%+v equalRows=%d found=%v", ranges, equalRows, found)
	}
}

func TestSumRangesAllEqual(t *testing.T) {
	t.Parallel()

	calls := 0
	ranges, equalRows, found, err := SumRanges("1", "10", "1", "10",
		func(base, width string, lo, hi *big.Int) ([]KeySum, []KeySum, error) {
			calls++
			sum := []KeySum{{Bucket: 0, Rows: 10, Sum: "55", Mix: "385"}}
			return sum, sum, nil
		})
	if err != nil {
		t.Fatalf("SumRanges: %v", err)
	}
	if !found {
		t.Fatal("bounds must be found")
	}
	if len(ranges) != 0 {
		t.Fatalf("equal sums must need no key reads, got %+v", ranges)
	}
	if equalRows != 10 {
		t.Fatalf("equalRows = %d, want 10", equalRows)
	}
	if calls == 0 {
		t.Fatal("sums must be called")
	}
}

func TestSumRangesDiffering(t *testing.T) {
	t.Parallel()

	ranges, equalRows, found, err := SumRanges("1", "10", "1", "10",
		func(base, width string, lo, hi *big.Int) ([]KeySum, []KeySum, error) {
			return []KeySum{{Bucket: 0, Rows: 5, Sum: "1", Mix: "1"}},
				[]KeySum{{Bucket: 0, Rows: 6, Sum: "2", Mix: "2"}}, nil
		})
	if err != nil {
		t.Fatalf("SumRanges: %v", err)
	}
	if !found || equalRows != 0 {
		t.Fatalf("found=%v equalRows=%d", found, equalRows)
	}
	if len(ranges) != 1 {
		t.Fatalf("ranges = %+v, want one", ranges)
	}
	if ranges[0].Rows != 6 {
		t.Fatalf("rows = %d, want the larger side, 6", ranges[0].Rows)
	}
	if ranges[0].Lo != nil {
		t.Fatalf("lower bound = %v, want open", ranges[0].Lo)
	}
}

func TestSumRangesPropagatesError(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("sum failed")
	ranges, _, found, err := SumRanges("1", "10", "1", "10",
		func(string, string, *big.Int, *big.Int) ([]KeySum, []KeySum, error) {
			return nil, nil, sentinel
		})
	if !errors.Is(err, sentinel) {
		t.Fatalf("SumRanges error = %v, want %v", err, sentinel)
	}
	if !found || ranges != nil {
		t.Fatalf("ranges=%+v found=%v", ranges, found)
	}
}

func TestJoinCanonical(t *testing.T) {
	t.Parallel()

	got := JoinCanonical([]string{"a", "b"})
	want := "CONCAT(IFNULL(a, CHAR(30)), CHAR(31), IFNULL(b, CHAR(30)))"
	if got != want {
		t.Fatalf("JoinCanonical = %q, want %q", got, want)
	}
	if JoinCanonical(nil) != "CONCAT()" {
		t.Fatalf("JoinCanonical(nil) = %q", JoinCanonical(nil))
	}
	if FingerprintNull != 30 || FingerprintSeparator != 31 {
		t.Fatalf("fingerprint constants = %d, %d", FingerprintNull, FingerprintSeparator)
	}
}

func TestCleanNameAndFileNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in, want string
	}{
		{"a_b-c", "a_b-c"},
		{"a/b", "a_b"},
		{"../etc/passwd", "___etc_passwd"},
		{"sé", "sé"},
		{"a b", "a_b"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := cleanName(tt.in); got != tt.want {
			t.Fatalf("cleanName(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
	if got := fixFileName("db", "tbl"); got != "db.tbl.sql" {
		t.Fatalf("fixFileName = %q", got)
	}
	start := time.Date(2026, 12, 11, 15, 4, 5, 0, time.UTC)
	if got := repairLogName("db", "tbl", start); got != "db.tbl.repair-20261211-150405.sql" {
		t.Fatalf("repairLogName = %q", got)
	}
	if strings.Contains(fixFileName("../x", "y"), "/") {
		t.Fatal("file names must not reach outside the output directory")
	}
}
