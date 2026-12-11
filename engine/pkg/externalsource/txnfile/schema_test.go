// Copyright 2026 TenSafe, Inc.
// Licensed under the Apache License, Version 2.0.

package txnfile

import (
	"encoding/json"
	"reflect"
	"testing"
)

func decimal(precision, scale int64) ColumnSchema {
	return ColumnSchema{Name: "n", Kind: "decimal", NativeType: "decimal", Precision: precision, Scale: scale}
}

func integer(bits uint8, unsignd bool) ColumnSchema {
	c := decimal(0, 0)
	c.IntegerBits, c.Unsigned = bits, unsignd
	// The digit count of the widest bound, which validate() requires.
	switch bits {
	case 8:
		c.Precision = 3
	case 16:
		c.Precision = 5
	case 24:
		c.Precision = 8
	case 32:
		c.Precision = 10
	case 64:
		c.Precision = 19
	}
	if unsignd {
		// Unsigned widths carry at most these digits.
		switch bits {
		case 8:
			c.Precision = 3
		case 16:
			c.Precision = 5
		case 24:
			c.Precision = 8
		case 32:
			c.Precision = 10
		case 64:
			c.Precision = 20
		}
	}
	return c
}

func TestNumericCompatiblePlainDecimals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		source ColumnSchema
		target ColumnSchema
		want   bool
	}{
		{"same decimal", decimal(10, 2), decimal(10, 2), true},
		{"different precision", decimal(10, 2), decimal(11, 2), false},
		{"different scale", decimal(10, 2), decimal(10, 3), false},
		{"non decimal source", ColumnSchema{Kind: "text"}, decimal(10, 2), false},
		{"non decimal target", decimal(10, 2), ColumnSchema{Kind: "text"}, false},
	}
	for _, tt := range tests {
		if got := NumericCompatible(tt.source, tt.target); got != tt.want {
			t.Fatalf("%s: NumericCompatible = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestNumericCompatibleIntegerRanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		source ColumnSchema
		target ColumnSchema
		want   bool
	}{
		{"int32 into int64", integer(32, false), integer(64, false), true},
		{"int64 into int32", integer(64, false), integer(32, false), false},
		{"uint32 into int64", integer(32, true), integer(64, false), true},
		{"uint32 into int32", integer(32, true), integer(32, false), false},
		{"int32 into uint32", integer(32, false), integer(32, true), false},
		{"uint8 into uint16", integer(8, true), integer(16, true), true},
		{"int16 into uint16 is rejected", integer(16, false), integer(16, true), false},
		// A physical integer source fits a wide decimal target when its whole
		// range does; the plain decimal source does not fit a narrow integer.
		{"int64 into decimal 65", integer(64, false), decimal(65, 0), true},
		{"decimal 65 into int32", decimal(65, 0), integer(32, false), false},
	}
	for _, tt := range tests {
		if got := NumericCompatible(tt.source, tt.target); got != tt.want {
			t.Fatalf("%s: NumericCompatible = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestNumericCompatibleRejectsInvalidIntegerSchemas(t *testing.T) {
	t.Parallel()

	misnumbered := integer(32, false)
	misnumbered.Precision = 9 // INT32 bounds have 10 digits
	if NumericCompatible(misnumbered, integer(64, false)) {
		t.Fatal("a mis-numbered integer precision must be rejected")
	}

	badBits := integer(64, false)
	badBits.IntegerBits = 48 // not a supported width
	if NumericCompatible(badBits, integer(64, false)) {
		t.Fatal("an unsupported integer width must be rejected")
	}

	scaled := integer(32, false)
	scaled.Scale = 2
	if NumericCompatible(scaled, integer(64, false)) {
		t.Fatal("an integer with a scale must be rejected")
	}

	tooWide := integer(64, false)
	tooWide.IntegerBits = 64
	tooWide.Unsigned = true
	tooWide.Precision = 65 // beyond the decimal limit
	if NumericCompatible(tooWide, integer(64, false)) {
		t.Fatal("precision above the decimal limit must be rejected")
	}
}

func testSchema() Schema {
	return Schema{
		Version:    1,
		SourceKind: "mysql",
		SourceID:   "source-1",
		Tables: []TableSchema{
			{
				Name: "t",
				Columns: []ColumnSchema{
					{Name: "id", Kind: "decimal", NativeType: "bigint", Precision: 20, Scale: 0},
					{Name: "name", Kind: "text", NativeType: "varchar", Length: 32},
				},
				PrimaryKey: []string{"id"},
			},
		},
	}
}

func TestEncodeDecodeSchemaRoundTrip(t *testing.T) {
	t.Parallel()

	in := testSchema()
	b, err := EncodeSchema(in)
	if err != nil {
		t.Fatalf("EncodeSchema: %v", err)
	}
	out, err := DecodeSchema(b)
	if err != nil {
		t.Fatalf("DecodeSchema: %v", err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}
}

func TestEncodeSchemaSortsTablesWithoutMutatingInput(t *testing.T) {
	t.Parallel()

	in := testSchema()
	second := in.Tables[0]
	second.Name = "a"
	in.Tables = []TableSchema{in.Tables[0], second}

	b, err := EncodeSchema(in)
	if err != nil {
		t.Fatalf("EncodeSchema: %v", err)
	}
	out, err := DecodeSchema(b)
	if err != nil {
		t.Fatalf("DecodeSchema: %v", err)
	}
	if len(out.Tables) != 2 || out.Tables[0].Name != "a" || out.Tables[1].Name != "t" {
		t.Fatalf("tables are not sorted: %+v", out.Tables)
	}
	if in.Tables[0].Name != "t" {
		t.Fatalf("EncodeSchema mutated its input: %+v", in.Tables)
	}
}

func TestEncodeSchemaRejectsInvalid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		edit func(*Schema)
	}{
		{"unknown source kind", func(s *Schema) { s.SourceKind = "db2" }},
		{"unsupported version", func(s *Schema) { s.Version = 3 }},
		{"missing source id", func(s *Schema) { s.SourceID = "" }},
		{"no tables in version one", func(s *Schema) { s.Tables = nil }},
		{"no primary key", func(s *Schema) { s.Tables[0].PrimaryKey = nil }},
		{"duplicate table", func(s *Schema) {
			s.Tables = append(s.Tables, s.Tables[0])
		}},
		{"unknown column kind", func(s *Schema) { s.Tables[0].Columns[0].Kind = "geometry" }},
		{"decimal without scale bound", func(s *Schema) {
			s.Tables[0].Columns[0].Precision = 66
		}},
		{"text without length", func(s *Schema) { s.Tables[0].Columns[1].Length = 0 }},
		{"nullable primary key", func(s *Schema) { s.Tables[0].Columns[0].Nullable = true }},
		{"primary key of unknown column", func(s *Schema) { s.Tables[0].PrimaryKey = []string{"missing"} }},
		{"namespaces in version one", func(s *Schema) {
			s.Namespaces = []NamespaceSchema{{Name: "default"}}
		}},
		{"dameng refused ordered ddl", func(s *Schema) { s.SourceKind = "dameng"; s.Version = 2 }},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := testSchema()
			tt.edit(&s)
			if _, err := EncodeSchema(s); err == nil {
				t.Fatal("EncodeSchema accepted an invalid schema")
			}
		})
	}
}

func TestDecodeSchemaRejectsBadInput(t *testing.T) {
	t.Parallel()

	valid, err := EncodeSchema(testSchema())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := DecodeSchema([]byte("{")); err == nil {
		t.Fatal("malformed JSON must be rejected")
	}
	if _, err := DecodeSchema(append(append([]byte{}, valid...), []byte("{}")...)); err == nil {
		t.Fatal("trailing JSON must be rejected")
	}

	var raw map[string]any
	if err := json.Unmarshal(valid, &raw); err != nil {
		t.Fatal(err)
	}
	raw["unknown"] = true
	withUnknown, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeSchema(withUnknown); err == nil {
		t.Fatal("unknown fields must be rejected")
	}
}
