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
	"strings"
	"testing"

	"github.com/pingcap/tidb/pkg/meta/model"
	"github.com/pingcap/tidb/pkg/parser/ast"
	"github.com/pingcap/tidb/pkg/parser/charset"
	"github.com/pingcap/tidb/pkg/parser/mysql"
	"github.com/pingcap/tidb/pkg/types"
)

func TestParseFingerprintMode(t *testing.T) {
	t.Parallel()

	for _, m := range []FingerprintMode{FingerprintOff, FingerprintAuto, FingerprintOn} {
		got, err := ParseFingerprintMode(string(m))
		if err != nil || got != m {
			t.Fatalf("ParseFingerprintMode(%q) = (%q,%v)", m, got, err)
		}
	}
	for _, s := range []string{"", "ON", "yes", " auto"} {
		if _, err := ParseFingerprintMode(s); err == nil {
			t.Fatalf("ParseFingerprintMode(%q) must fail", s)
		}
	}
	if FingerprintMinRows != 1000000 {
		t.Fatalf("FingerprintMinRows = %d", FingerprintMinRows)
	}
}

func testColumn(tp byte, decimal int, cs string) *model.ColumnInfo {
	col := &model.ColumnInfo{
		Name:      ast.NewCIStr("col"),
		FieldType: *types.NewFieldType(tp),
	}
	col.SetDecimal(decimal)
	if cs != "" {
		col.SetCharset(cs)
	}
	return col
}

func TestCanonicalKindOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		col  *model.ColumnInfo
		want CanonicalKind
	}{
		{"tinyint", testColumn(mysql.TypeTiny, -1, ""), CanonicalInteger},
		{"short", testColumn(mysql.TypeShort, -1, ""), CanonicalInteger},
		{"int24", testColumn(mysql.TypeInt24, -1, ""), CanonicalInteger},
		{"long", testColumn(mysql.TypeLong, -1, ""), CanonicalInteger},
		{"longlong", testColumn(mysql.TypeLonglong, -1, ""), CanonicalInteger},
		{"decimal integer", testColumn(mysql.TypeNewDecimal, 0, ""), CanonicalInteger},
		{"decimal fraction", testColumn(mysql.TypeNewDecimal, 2, ""), CanonicalDecimal},
		{"string binary", testColumn(mysql.TypeString, -1, charset.CharsetBin), CanonicalBinary},
		{"char", testColumn(mysql.TypeString, -1, "utf8mb4"), CanonicalChar},
		{"varchar", testColumn(mysql.TypeVarchar, -1, "utf8mb4"), CanonicalString},
		{"varstring", testColumn(mysql.TypeVarString, -1, "utf8mb4"), CanonicalString},
		{"blob binary", testColumn(mysql.TypeBlob, -1, charset.CharsetBin), CanonicalBinary},
		{"datetime", testColumn(mysql.TypeDatetime, 0, ""), CanonicalDatetime},
		{"datetime fraction", testColumn(mysql.TypeDatetime, 3, ""), CanonicalDatetimeFraction},
		{"date", testColumn(mysql.TypeDate, -1, ""), CanonicalDate},
		{"float has no canonical text", testColumn(mysql.TypeFloat, -1, ""), CanonicalNone},
		{"json has no canonical text", testColumn(mysql.TypeJSON, -1, ""), CanonicalNone},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := CanonicalKindOf(tt.col); got != tt.want {
				t.Fatalf("CanonicalKindOf = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestMySQLCanonical(t *testing.T) {
	t.Parallel()

	tests := []struct {
		kind CanonicalKind
		want string
	}{
		{CanonicalInteger, "CAST(`c` AS CHAR)"},
		{CanonicalChar, "RTRIM(`c`)"},
		{CanonicalString, "`c`"},
		{CanonicalDatetime, "DATE_FORMAT(`c`, '%Y-%m-%d %H:%i:%s')"},
		{CanonicalDatetimeFraction, "DATE_FORMAT(`c`, '%Y-%m-%d %H:%i:%s.%f')"},
		{CanonicalDate, "DATE_FORMAT(`c`, '%Y-%m-%d')"},
		{CanonicalBinary, "HEX(`c`)"},
	}
	for _, tt := range tests {
		got, ok := MySQLCanonical("`c`", tt.kind)
		if !ok || got != tt.want {
			t.Fatalf("MySQLCanonical(%d) = (%q,%v), want (%q,true)", tt.kind, got, ok, tt.want)
		}
	}

	dec, ok := MySQLCanonical("`c`", CanonicalDecimal)
	if !ok {
		t.Fatal("CanonicalDecimal must have canonical text")
	}
	if !strings.Contains(dec, "TRIM(TRAILING '0' FROM CAST(`c` AS CHAR))") ||
		!strings.HasPrefix(dec, "CASE WHEN ") {
		t.Fatalf("decimal canonical text = %q", dec)
	}
	if _, ok := MySQLCanonical("`c`", CanonicalNone); ok {
		t.Fatal("CanonicalNone must have no canonical text")
	}
}

func TestTiDBCanonical(t *testing.T) {
	t.Parallel()

	col := testColumn(mysql.TypeLonglong, -1, "")
	col.Name = ast.NewCIStr(`weird` + "`" + `name`)
	got, ok := TiDBCanonical(col)
	if !ok {
		t.Fatal("an integer column must have canonical text")
	}
	want := "CAST(`weird``name` AS CHAR)"
	if got != want {
		t.Fatalf("TiDBCanonical = %q, want %q", got, want)
	}

	if _, ok := TiDBCanonical(testColumn(mysql.TypeFloat, -1, "")); ok {
		t.Fatal("a float column must have no canonical text")
	}
}
