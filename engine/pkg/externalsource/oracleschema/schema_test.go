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

import "testing"

func TestNumberTypeBoundaries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		precision int64
		scale     int64
		want      string
		ok        bool
	}{
		{name: "unconstrained number", precision: -1, scale: -1, want: "DECIMAL(65,30)", ok: true},
		{name: "scale above a decimal", precision: 10, scale: 31, want: "", ok: false},
		{name: "scale at the decimal limit", precision: 40, scale: 30, want: "DECIMAL(40,30)", ok: true},
		{name: "number star scale", precision: -1, scale: 2, want: "DECIMAL(38,2)", ok: true},
		{name: "number star zero", precision: -1, scale: 0, want: "DECIMAL(38,0)", ok: true},
		{name: "single digit int", precision: 5, scale: 0, want: "INT", ok: true},
		{name: "nine digits int", precision: 9, scale: 0, want: "INT", ok: true},
		{name: "ten digits bigint", precision: 10, scale: 0, want: "BIGINT", ok: true},
		{name: "eighteen digits bigint", precision: 18, scale: 0, want: "BIGINT", ok: true},
		{name: "nineteen digits decimal", precision: 19, scale: 0, want: "DECIMAL(19,0)", ok: true},
		{name: "negative scale too wide", precision: 38, scale: -28, want: "", ok: false},
		{name: "negative scale at limit", precision: 38, scale: -27, want: "DECIMAL(65,0)", ok: true},
		{name: "precision covers scale", precision: 3, scale: 5, want: "DECIMAL(5,5)", ok: true},
		{name: "fraction only", precision: 2, scale: 2, want: "DECIMAL(2,2)", ok: true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := numberType(tt.precision, tt.scale)
			if ok != tt.ok || got != tt.want {
				t.Fatalf("numberType(%d,%d) = (%q,%v), want (%q,%v)",
					tt.precision, tt.scale, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestTiDBType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		col  Column
		want string
		ok   bool
	}{
		{name: "number", col: Column{DataType: "NUMBER", Precision: 10, Scale: 2}, want: "DECIMAL(10,2)", ok: true},
		{name: "number lowercase", col: Column{DataType: " number ", Precision: 5, Scale: 0}, want: "INT", ok: true},
		{name: "decimal", col: Column{DataType: "DECIMAL", Precision: 10, Scale: 0}, want: "BIGINT", ok: true},
		{name: "numeric", col: Column{DataType: "NUMERIC", Precision: 3, Scale: 5}, want: "DECIMAL(5,5)", ok: true},
		{name: "int", col: Column{DataType: "INT"}, want: "INT", ok: true},
		{name: "integer", col: Column{DataType: "INTEGER"}, want: "INT", ok: true},
		{name: "bigint", col: Column{DataType: "BIGINT"}, want: "BIGINT", ok: true},
		{name: "smallint", col: Column{DataType: "SMALLINT"}, want: "SMALLINT", ok: true},
		{name: "tinyint", col: Column{DataType: "TINYINT"}, want: "TINYINT", ok: true},
		{name: "double", col: Column{DataType: "DOUBLE"}, want: "DOUBLE", ok: true},
		{name: "real", col: Column{DataType: "REAL"}, want: "FLOAT", ok: true},
		{name: "binary double", col: Column{DataType: "BINARY_DOUBLE"}, want: "DOUBLE", ok: true},
		{name: "binary float", col: Column{DataType: "BINARY_FLOAT"}, want: "FLOAT", ok: true},
		{name: "dameng bit", col: Column{DataType: "BIT"}, want: "TINYINT(1)", ok: true},
		{name: "float small", col: Column{DataType: "FLOAT", Precision: 49}, want: "DOUBLE", ok: true},
		{name: "float too wide", col: Column{DataType: "FLOAT", Precision: 50}, want: "DECIMAL(65,30)", ok: true},
		{name: "float unconstrained", col: Column{DataType: "FLOAT", Precision: -1}, want: "DECIMAL(65,30)", ok: true},
		{name: "date keeps time", col: Column{DataType: "DATE"}, want: "DATETIME", ok: true},
		{name: "dameng datetime", col: Column{DataType: "DATETIME", Scale: 3}, want: "DATETIME(3)", ok: true},
		{name: "dameng datetime clamps high", col: Column{DataType: "DATETIME", Scale: 9}, want: "DATETIME(6)", ok: true},
		{name: "dameng datetime clamps low", col: Column{DataType: "DATETIME", Scale: -1}, want: "DATETIME(0)", ok: true},
		{name: "timestamp default", col: Column{DataType: "TIMESTAMP", Scale: -1}, want: "DATETIME(6)", ok: true},
		{name: "timestamp zero scale", col: Column{DataType: "TIMESTAMP"}, want: "DATETIME(0)", ok: true},
		{name: "timestamp fsp", col: Column{DataType: "TIMESTAMP(3)"}, want: "DATETIME(3)", ok: true},
		{name: "timestamp fsp clamps", col: Column{DataType: "TIMESTAMP(9)"}, want: "DATETIME(6)", ok: true},
		{name: "preserved zoned timestamp", col: Column{DataType: "TIMESTAMP(9) WITH TIME ZONE"}, want: "LONGTEXT", ok: true},
		{name: "zoned timestamp fsp", col: Column{DataType: "TIMESTAMP(3) WITH TIME ZONE"}, want: "DATETIME(3)", ok: true},
		{name: "local zoned timestamp", col: Column{DataType: "TIMESTAMP(3) WITH LOCAL TIME ZONE"}, want: "DATETIME(3)", ok: true},
		{name: "rowid", col: Column{DataType: "ROWID"}, want: "VARCHAR(18)", ok: true},
		{name: "urowid", col: Column{DataType: "UROWID"}, want: "VARCHAR(4000)", ok: true},
		{name: "xmltype", col: Column{DataType: "XMLTYPE"}, want: "LONGTEXT", ok: true},
		{name: "bfile", col: Column{DataType: "BFILE"}, want: "VARCHAR(4000)", ok: true},
		{name: "long", col: Column{DataType: "LONG"}, want: "LONGTEXT", ok: true},
		{name: "varchar2 char length", col: Column{DataType: "VARCHAR2", DataLength: 30, CharLength: 20}, want: "VARCHAR(20)", ok: true},
		{name: "varchar2 data length", col: Column{DataType: "VARCHAR2", DataLength: 30}, want: "VARCHAR(30)", ok: true},
		{name: "varchar2 empty length", col: Column{DataType: "VARCHAR2"}, want: "VARCHAR(1)", ok: true},
		{name: "char", col: Column{DataType: "CHAR", CharLength: 10}, want: "CHAR(10)", ok: true},
		{name: "char at limit", col: Column{DataType: "CHAR", CharLength: 255}, want: "CHAR(255)", ok: true},
		{name: "char over limit", col: Column{DataType: "CHAR", CharLength: 256}, want: "VARCHAR(256)", ok: true},
		{name: "raw", col: Column{DataType: "RAW", DataLength: 16}, want: "VARBINARY(16)", ok: true},
		{name: "raw empty", col: Column{DataType: "RAW"}, want: "VARBINARY(1)", ok: true},
		{name: "text", col: Column{DataType: "TEXT"}, want: "LONGTEXT", ok: true},
		{name: "interval", col: Column{DataType: "INTERVAL DAY TO SECOND"}, want: "VARCHAR(64)", ok: true},
		{name: "clob", col: Column{DataType: "CLOB"}, want: "LONGTEXT", ok: true},
		{name: "nclob", col: Column{DataType: "NCLOB"}, want: "LONGTEXT", ok: true},
		{name: "blob", col: Column{DataType: "BLOB"}, want: "LONGBLOB", ok: true},
		{name: "unknown", col: Column{DataType: "GEOMETRY"}, want: "", ok: false},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := TiDBType(tt.col)
			if ok != tt.ok || got != tt.want {
				t.Fatalf("TiDBType(%+v) = (%q,%v), want (%q,%v)", tt.col, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestTiDBTypeYashan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		col  Column
		want string
		ok   bool
	}{
		{name: "xmltype", col: Column{DataType: "XMLTYPE"}, want: "LONGTEXT", ok: true},
		{name: "xml", col: Column{DataType: "XML"}, want: "LONGTEXT", ok: true},
		{name: "timestamp with time zone", col: Column{DataType: "TIMESTAMP(3) WITH TIME ZONE"}, want: "VARCHAR(64)", ok: true},
		{name: "timestamp with local time zone", col: Column{DataType: "TIMESTAMP(3) WITH LOCAL TIME ZONE"}, want: "VARCHAR(64)", ok: true},
		{name: "bit", col: Column{DataType: "BIT", DataLength: 8}, want: "BIT(8)", ok: true},
		{name: "bit empty", col: Column{DataType: "BIT"}, want: "BIT(1)", ok: true},
		{name: "bit too wide", col: Column{DataType: "BIT", DataLength: 65}, want: "", ok: false},
		{name: "bit negative length", col: Column{DataType: "BIT", DataLength: -2}, want: "", ok: false},
		{name: "boolean", col: Column{DataType: "BOOLEAN"}, want: "BOOLEAN", ok: true},
		{name: "time", col: Column{DataType: "TIME"}, want: "TIME(6)", ok: true},
		{name: "json", col: Column{DataType: "JSON"}, want: "JSON", ok: true},
		{name: "falls back to oracle mapping", col: Column{DataType: "NUMBER", Precision: 5, Scale: 0}, want: "INT", ok: true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := TiDBTypeYashan(tt.col)
			if ok != tt.ok || got != tt.want {
				t.Fatalf("TiDBTypeYashan(%+v) = (%q,%v), want (%q,%v)", tt.col, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestZonedTimestampPredicates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		dataType string
		preserve bool
		utc      bool
	}{
		{"TIMESTAMP(7) WITH TIME ZONE", true, false},
		{"TIMESTAMP(8) WITH TIME ZONE", true, false},
		{"TIMESTAMP(9) WITH TIME ZONE", true, false},
		{"TIMESTAMP(6) WITH TIME ZONE", false, true},
		{"TIMESTAMP(3) WITH TIME ZONE", false, true},
		{"TIMESTAMP WITH TIME ZONE", false, true},
		{"TIMESTAMP(3) WITH LOCAL TIME ZONE", false, true},
		{"TIMESTAMP(9) WITH LOCAL TIME ZONE", false, false},
		{"TIMESTAMP(9)", false, false},
		{"DATE", false, false},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.dataType, func(t *testing.T) {
			t.Parallel()
			if got := PreserveZonedTimestamp(tt.dataType); got != tt.preserve {
				t.Fatalf("PreserveZonedTimestamp(%q) = %v, want %v", tt.dataType, got, tt.preserve)
			}
			if got := UTCZonedTimestamp(tt.dataType); got != tt.utc {
				t.Fatalf("UTCZonedTimestamp(%q) = %v, want %v", tt.dataType, got, tt.utc)
			}
		})
	}
}

func TestTypeText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		col  Column
		want string
	}{
		{Column{DataType: "NUMBER", Precision: 10, Scale: 2}, "NUMBER(10,2)"},
		{Column{DataType: "number", Scale: 2, Precision: -1}, "NUMBER(*,2)"},
		{Column{DataType: "DECIMAL", Precision: 10, Scale: 0}, "DECIMAL(10,0)"},
		{Column{DataType: "NUMERIC", Scale: 4, Precision: -1}, "NUMERIC(*,4)"},
		{Column{DataType: "FLOAT", Precision: 12}, "FLOAT(12)"},
		{Column{DataType: "varchar2"}, "VARCHAR2"},
		{Column{DataType: "NUMBER", Precision: -1, Scale: -1}, "NUMBER"},
	}
	for _, tt := range tests {
		if got := TypeText(tt.col); got != tt.want {
			t.Fatalf("TypeText(%+v) = %q, want %q", tt.col, got, tt.want)
		}
	}
}
