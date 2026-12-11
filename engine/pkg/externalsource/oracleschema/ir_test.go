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

package oracleschema

import (
	"reflect"
	"testing"

	"github.com/pingcap/ticdc/pkg/ir"
)

func TestIRType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		col  Column
		want ir.Type
		ok   bool
	}{
		{
			name: "unconstrained number",
			col:  Column{DataType: "NUMBER", Precision: -1, Scale: -1},
			want: ir.Type{SourceName: "NUMBER", Kind: ir.KindDecimal},
			ok:   true,
		},
		{
			name: "number star scale",
			col:  Column{DataType: "NUMBER", Precision: -1, Scale: 2},
			want: ir.Type{SourceName: "NUMBER(*,2)", Kind: ir.KindDecimal, Precision: 38, Scale: 2},
			ok:   true,
		},
		{
			name: "int 32",
			col:  Column{DataType: "NUMBER", Precision: 5, Scale: 0},
			want: ir.Type{SourceName: "NUMBER(5,0)", Kind: ir.KindInt, Bits: 32},
			ok:   true,
		},
		{
			name: "int 64",
			col:  Column{DataType: "NUMBER", Precision: 10, Scale: 0},
			want: ir.Type{SourceName: "NUMBER(10,0)", Kind: ir.KindInt, Bits: 64},
			ok:   true,
		},
		{
			name: "decimal precision",
			col:  Column{DataType: "NUMBER", Precision: 19, Scale: 0},
			want: ir.Type{SourceName: "NUMBER(19,0)", Kind: ir.KindDecimal, Precision: 19, Scale: 0},
			ok:   true,
		},
		{
			name: "decimal fraction",
			col:  Column{DataType: "NUMBER", Precision: 3, Scale: 5},
			want: ir.Type{SourceName: "NUMBER(3,5)", Kind: ir.KindDecimal, Precision: 5, Scale: 5},
			ok:   true,
		},
		{
			name: "negative scale keeps all digits",
			col:  Column{DataType: "NUMBER", Precision: 38, Scale: -28},
			want: ir.Type{SourceName: "NUMBER(38,-28)", Kind: ir.KindDecimal, Precision: 66},
			ok:   true,
		},
		{
			name: "oracle integer",
			col:  Column{DataType: "INTEGER"},
			want: ir.Type{SourceName: "INTEGER", Kind: ir.KindInt, Bits: 32},
			ok:   true,
		},
		{
			name: "oracle bigint",
			col:  Column{DataType: "BIGINT"},
			want: ir.Type{SourceName: "BIGINT", Kind: ir.KindInt, Bits: 64},
			ok:   true,
		},
		{
			name: "oracle smallint",
			col:  Column{DataType: "SMALLINT"},
			want: ir.Type{SourceName: "SMALLINT", Kind: ir.KindInt, Bits: 16},
			ok:   true,
		},
		{
			name: "oracle tinyint",
			col:  Column{DataType: "TINYINT"},
			want: ir.Type{SourceName: "TINYINT", Kind: ir.KindInt, Bits: 8},
			ok:   true,
		},
		{
			name: "binary double",
			col:  Column{DataType: "BINARY_DOUBLE"},
			want: ir.Type{SourceName: "BINARY_DOUBLE", Kind: ir.KindFloat64},
			ok:   true,
		},
		{
			name: "binary float",
			col:  Column{DataType: "BINARY_FLOAT"},
			want: ir.Type{SourceName: "BINARY_FLOAT", Kind: ir.KindFloat32},
			ok:   true,
		},
		{
			name: "dameng bit is a bool",
			col:  Column{DataType: "BIT"},
			want: ir.Type{SourceName: "BIT", Kind: ir.KindBool},
			ok:   true,
		},
		{
			name: "float small is a double",
			col:  Column{DataType: "FLOAT", Precision: 49},
			want: ir.Type{SourceName: "FLOAT(49)", Kind: ir.KindFloat64},
			ok:   true,
		},
		{
			name: "float wide is decimal",
			col:  Column{DataType: "FLOAT", Precision: 50},
			want: ir.Type{SourceName: "FLOAT(50)", Kind: ir.KindDecimal},
			ok:   true,
		},
		{
			name: "date",
			col:  Column{DataType: "DATE"},
			want: ir.Type{SourceName: "DATE", Kind: ir.KindTimestamp},
			ok:   true,
		},
		{
			name: "dameng datetime",
			col:  Column{DataType: "DATETIME", Scale: 4},
			want: ir.Type{SourceName: "DATETIME", Kind: ir.KindTimestamp, FracDigits: 4},
			ok:   true,
		},
		{
			name: "timestamp default fsp",
			col:  Column{DataType: "TIMESTAMP", Scale: -1},
			want: ir.Type{SourceName: "TIMESTAMP", Kind: ir.KindTimestamp, FracDigits: 6},
			ok:   true,
		},
		{
			name: "timestamp zero fsp",
			col:  Column{DataType: "TIMESTAMP"},
			want: ir.Type{SourceName: "TIMESTAMP", Kind: ir.KindTimestamp, FracDigits: 0},
			ok:   true,
		},
		{
			name: "timestamp fsp clamps",
			col:  Column{DataType: "TIMESTAMP(9)"},
			want: ir.Type{SourceName: "TIMESTAMP(9)", Kind: ir.KindTimestamp, FracDigits: 6},
			ok:   true,
		},
		{
			name: "preserved zoned timestamp is text",
			col:  Column{DataType: "TIMESTAMP(9) WITH TIME ZONE"},
			want: ir.Type{SourceName: "TIMESTAMP(9) WITH TIME ZONE", Kind: ir.KindString},
			ok:   true,
		},
		{
			name: "zoned timestamp",
			col:  Column{DataType: "TIMESTAMP(3) WITH TIME ZONE"},
			want: ir.Type{SourceName: "TIMESTAMP(3) WITH TIME ZONE", Kind: ir.KindTimestampTZ, FracDigits: 3},
			ok:   true,
		},
		{
			name: "local zoned timestamp",
			col:  Column{DataType: "TIMESTAMP(3) WITH LOCAL TIME ZONE"},
			want: ir.Type{SourceName: "TIMESTAMP(3) WITH LOCAL TIME ZONE", Kind: ir.KindTimestampTZ, FracDigits: 3},
			ok:   true,
		},
		{
			name: "wide local zoned timestamp",
			col:  Column{DataType: "TIMESTAMP(9) WITH LOCAL TIME ZONE"},
			want: ir.Type{SourceName: "TIMESTAMP(9) WITH LOCAL TIME ZONE", Kind: ir.KindTimestamp, FracDigits: 6},
			ok:   true,
		},
		{
			name: "rowid",
			col:  Column{DataType: "ROWID"},
			want: ir.Type{SourceName: "ROWID", Kind: ir.KindString, Length: 18},
			ok:   true,
		},
		{
			name: "varchar2",
			col:  Column{DataType: "VARCHAR2", DataLength: 30, CharLength: 20},
			want: ir.Type{SourceName: "VARCHAR2", Kind: ir.KindString, Length: 20},
			ok:   true,
		},
		{
			name: "char is fixed",
			col:  Column{DataType: "CHAR", CharLength: 10},
			want: ir.Type{SourceName: "CHAR", Kind: ir.KindString, Length: 10, Fixed: true},
			ok:   true,
		},
		{
			name: "raw is bytes",
			col:  Column{DataType: "RAW", DataLength: 16},
			want: ir.Type{SourceName: "RAW", Kind: ir.KindBytes, Length: 16},
			ok:   true,
		},
		{
			name: "interval is text",
			col:  Column{DataType: "INTERVAL DAY TO SECOND"},
			want: ir.Type{SourceName: "INTERVAL DAY TO SECOND", Kind: ir.KindString, Length: 64},
			ok:   true,
		},
		{
			name: "clob is text",
			col:  Column{DataType: "CLOB"},
			want: ir.Type{SourceName: "CLOB", Kind: ir.KindString},
			ok:   true,
		},
		{
			name: "blob is bytes",
			col:  Column{DataType: "BLOB"},
			want: ir.Type{SourceName: "BLOB", Kind: ir.KindBytes},
			ok:   true,
		},
		{
			name: "unknown",
			col:  Column{DataType: "GEOMETRY"},
			want: ir.Type{SourceName: "GEOMETRY"},
			ok:   false,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := IRType(tt.col)
			if ok != tt.ok {
				t.Fatalf("IRType(%+v) ok = %v, want %v", tt.col, ok, tt.ok)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("IRType(%+v) = %+v, want %+v", tt.col, got, tt.want)
			}
		})
	}
}

func TestIRTypeYashan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		col  Column
		want ir.Type
		ok   bool
	}{
		{
			name: "xmltype is text",
			col:  Column{DataType: "XMLTYPE"},
			want: ir.Type{SourceName: "XMLTYPE", Kind: ir.KindString},
			ok:   true,
		},
		{
			name: "xml is text",
			col:  Column{DataType: "XML"},
			want: ir.Type{SourceName: "XML", Kind: ir.KindString},
			ok:   true,
		},
		{
			name: "timestamp with time zone",
			col:  Column{DataType: "TIMESTAMP(3) WITH TIME ZONE"},
			want: ir.Type{SourceName: "TIMESTAMP(3) WITH TIME ZONE", Kind: ir.KindTimestampTZ, FracDigits: 3},
			ok:   true,
		},
		{
			name: "timestamp with local time zone",
			col:  Column{DataType: "TIMESTAMP(3) WITH LOCAL TIME ZONE"},
			want: ir.Type{SourceName: "TIMESTAMP(3) WITH LOCAL TIME ZONE", Kind: ir.KindTimestampTZ, FracDigits: 3},
			ok:   true,
		},
		{
			name: "bit string",
			col:  Column{DataType: "BIT", DataLength: 8},
			want: ir.Type{SourceName: "BIT", Kind: ir.KindBit, Length: 8},
			ok:   true,
		},
		{
			name: "bit string empty length",
			col:  Column{DataType: "BIT"},
			want: ir.Type{SourceName: "BIT", Kind: ir.KindBit, Length: 1},
			ok:   true,
		},
		{
			name: "bit string too wide",
			col:  Column{DataType: "BIT", DataLength: 65},
			want: ir.Type{SourceName: "BIT"},
			ok:   false,
		},
		{
			name: "negative bit length",
			col:  Column{DataType: "BIT", DataLength: -2},
			want: ir.Type{SourceName: "BIT"},
			ok:   false,
		},
		{
			name: "boolean",
			col:  Column{DataType: "BOOLEAN"},
			want: ir.Type{SourceName: "BOOLEAN", Kind: ir.KindBool},
			ok:   true,
		},
		{
			name: "time",
			col:  Column{DataType: "TIME"},
			want: ir.Type{SourceName: "TIME", Kind: ir.KindTime, FracDigits: 6},
			ok:   true,
		},
		{
			name: "json",
			col:  Column{DataType: "JSON"},
			want: ir.Type{SourceName: "JSON", Kind: ir.KindJSON},
			ok:   true,
		},
		{
			name: "falls back to oracle mapping",
			col:  Column{DataType: "NUMBER", Precision: 5, Scale: 0},
			want: ir.Type{SourceName: "NUMBER(5,0)", Kind: ir.KindInt, Bits: 32},
			ok:   true,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := IRTypeYashan(tt.col)
			if ok != tt.ok {
				t.Fatalf("IRTypeYashan(%+v) ok = %v, want %v", tt.col, ok, tt.ok)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("IRTypeYashan(%+v) = %+v, want %+v", tt.col, got, tt.want)
			}
		})
	}
}

func TestIRTypeCharLengthFallbacks(t *testing.T) {
	t.Parallel()

	// CharLength 0 falls back to DataLength, which itself never goes below 1.
	got, ok := IRType(Column{DataType: "NCHAR", DataLength: 0})
	if !ok {
		t.Fatal("NCHAR must be supported")
	}
	if got.Kind != ir.KindString || got.Length != 1 || !got.Fixed {
		t.Fatalf("NCHAR length fallback = %+v", got)
	}
}
