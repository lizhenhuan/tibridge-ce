// Copyright 2026 TenSafe, Inc.
// Licensed under the Apache License, Version 2.0.

package oraclebidir

import (
	"errors"
	"strings"
	"testing"

	"github.com/pingcap/ticdc/pkg/externalsource"
)

func TestCommonIdentifier(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want bool
	}{
		{"APP", true},
		{"app", true},
		{"_app", true},
		{"app_1$#", true},
		{strings.Repeat("a", 63), true},
		{strings.Repeat("a", 64), false},
		{"1app", false},
		{"app.name", false},
		{"app name", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := CommonIdentifier(tt.in); got != tt.want {
			t.Fatalf("CommonIdentifier(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestCommonTable(t *testing.T) {
	t.Parallel()

	got, err := CommonTable("app.orders")
	if err != nil {
		t.Fatalf("CommonTable: %v", err)
	}
	if got != `"app"."orders"` {
		t.Fatalf("CommonTable = %q", got)
	}

	for _, name := range []string{"", "app", "app.orders.extra", "app..orders", "app.1orders", "a b.c"} {
		if _, err := CommonTable(name); err == nil {
			t.Fatalf("CommonTable(%q) should fail", name)
		}
	}
}

func TestTable(t *testing.T) {
	t.Parallel()

	got, err := Table("APP.ORDERS")
	if err != nil {
		t.Fatalf("Table: %v", err)
	}
	if got != `"APP"."ORDERS"` {
		t.Fatalf("Table = %q", got)
	}

	for _, name := range []string{
		"app.orders", // lowercase is not a canonical Oracle identifier
		"APP",
		"APP.ORDERS.EXTRA",
		"APP.1ORDERS",
		strings.Repeat("A", 31) + ".T",
	} {
		if _, err := Table(name); err == nil {
			t.Fatalf("Table(%q) should fail", name)
		}
	}
}

func TestSite(t *testing.T) {
	t.Parallel()

	for _, site := range []string{"site-a", "site.a", "Site_1", "A"} {
		if !Site(site) {
			t.Fatalf("Site(%q) = false, want true", site)
		}
	}
	for _, site := range []string{"", "-site", ".site", "spa ce", strings.Repeat("a", 65)} {
		if Site(site) {
			t.Fatalf("Site(%q) = true, want false", site)
		}
	}
}

func TestSupported(t *testing.T) {
	t.Parallel()

	for _, typ := range []string{"NUMBER", "FLOAT", "VARCHAR2", "NVARCHAR2", "DATE", "RAW", "TIMESTAMP", "TIMESTAMP(9)"} {
		if !Supported(typ) {
			t.Fatalf("Supported(%q) = false, want true", typ)
		}
	}
	for _, typ := range []string{"", "CLOB", "BLOB", "TIMESTAMP(10)", "timestamp", "NUMBER(10)"} {
		if Supported(typ) {
			t.Fatalf("Supported(%q) = true, want false", typ)
		}
	}
}

func ledgerRow(values ...externalsource.Column) externalsource.RowChange {
	return externalsource.RowChange{Op: externalsource.OpInsert, After: values}
}

func TestMarker(t *testing.T) {
	t.Parallel()

	digest := strings.Repeat("a", 64)
	valid := ledgerRow(
		externalsource.Column{Name: "TX_ID", Value: digest},
		externalsource.Column{Name: "PAYLOAD_HASH", Value: digest},
		externalsource.Column{Name: "ORIGIN_SITE", Value: "site-a"},
	)
	if err := Marker(valid); err != nil {
		t.Fatalf("valid ledger row rejected: %v", err)
	}

	tests := []struct {
		name string
		row  externalsource.RowChange
	}{
		{
			name: "not an insert",
			row:  externalsource.RowChange{Op: externalsource.OpUpdate, After: valid.After},
		},
		{
			name: "incomplete image",
			row:  ledgerRow(externalsource.Column{Name: "TX_ID", Value: digest}),
		},
		{
			name: "null value",
			row: ledgerRow(
				externalsource.Column{Name: "TX_ID", Value: digest, Null: true},
				externalsource.Column{Name: "PAYLOAD_HASH", Value: digest},
				externalsource.Column{Name: "ORIGIN_SITE", Value: "site-a"},
			),
		},
		{
			name: "raw value",
			row: ledgerRow(
				externalsource.Column{Name: "TX_ID", Value: digest, Raw: true},
				externalsource.Column{Name: "PAYLOAD_HASH", Value: digest},
				externalsource.Column{Name: "ORIGIN_SITE", Value: "site-a"},
			),
		},
		{
			name: "bits value",
			row: ledgerRow(
				externalsource.Column{Name: "TX_ID", Value: digest, Bits: true},
				externalsource.Column{Name: "PAYLOAD_HASH", Value: digest},
				externalsource.Column{Name: "ORIGIN_SITE", Value: "site-a"},
			),
		},
		{
			name: "duplicate column",
			row: ledgerRow(
				externalsource.Column{Name: "TX_ID", Value: digest},
				externalsource.Column{Name: "TX_ID", Value: digest},
				externalsource.Column{Name: "ORIGIN_SITE", Value: "site-a"},
			),
		},
		{
			name: "bad tx digest",
			row: ledgerRow(
				externalsource.Column{Name: "TX_ID", Value: "not-a-digest"},
				externalsource.Column{Name: "PAYLOAD_HASH", Value: digest},
				externalsource.Column{Name: "ORIGIN_SITE", Value: "site-a"},
			),
		},
		{
			name: "uppercase digest",
			row: ledgerRow(
				externalsource.Column{Name: "TX_ID", Value: strings.ToUpper(digest)},
				externalsource.Column{Name: "PAYLOAD_HASH", Value: digest},
				externalsource.Column{Name: "ORIGIN_SITE", Value: "site-a"},
			),
		},
		{
			name: "bad payload hash",
			row: ledgerRow(
				externalsource.Column{Name: "TX_ID", Value: digest},
				externalsource.Column{Name: "PAYLOAD_HASH", Value: "x"},
				externalsource.Column{Name: "ORIGIN_SITE", Value: "site-a"},
			),
		},
		{
			name: "bad site",
			row: ledgerRow(
				externalsource.Column{Name: "TX_ID", Value: digest},
				externalsource.Column{Name: "PAYLOAD_HASH", Value: digest},
				externalsource.Column{Name: "ORIGIN_SITE", Value: "-bad"},
			),
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := Marker(tt.row); err == nil {
				t.Fatalf("Marker accepted invalid row: %+v", tt.row)
			}
		})
	}
}

func TestConflictError(t *testing.T) {
	t.Parallel()

	c := &Conflict{Kind: "update conflict", Table: "APP.ORDERS", Row: 3}
	want := "bidirectional conflict: update conflict at APP.ORDERS"
	if got := c.Error(); got != want {
		t.Fatalf("Error = %q, want %q", got, want)
	}
	if c.Unwrap() == nil {
		t.Fatal("Unwrap must return the feed error")
	}
}

func TestUniqueViolation(t *testing.T) {
	t.Parallel()

	if !uniqueViolation(errors.New("ORA-00001: unique constraint violated")) {
		t.Fatal("ORA-00001 error must be a unique violation")
	}
	if !uniqueViolation(errors.New("  ORA-00001: violated")) {
		t.Fatal("leading spaces must be trimmed")
	}
	if uniqueViolation(errors.New("ORA-00000: normal")) {
		t.Fatal("other errors must not be unique violations")
	}
}

func TestRowConflictHashes(t *testing.T) {
	t.Parallel()

	row := externalsource.RowChange{
		SourceTable: "APP.ORDERS",
		Op:          externalsource.OpUpdate,
		Before: []externalsource.Column{
			{Name: "ID", Value: "1", Key: true},
			{Name: "NAME", Value: "old"},
		},
		After: []externalsource.Column{
			{Name: "ID", Value: "1", Key: true},
			{Name: "NAME", Value: "new"},
		},
	}
	c := rowConflict("update conflict", 2, row)
	if c.Kind != "update conflict" {
		t.Fatalf("Kind = %q", c.Kind)
	}
	if c.Row != 2 || c.Table != "APP.ORDERS" {
		t.Fatalf("unexpected conflict identity: %+v", c)
	}
	if len(c.KeyHash) != 64 || len(c.ExpectedHash) != 64 {
		t.Fatalf("hashes must be hex sha256: %+v", c)
	}

	insert := row
	insert.Op = externalsource.OpInsert
	insert.Before = nil
	ci := rowConflict("update conflict", 0, insert)
	if ci.Kind != "insert conflict: update conflict" {
		t.Fatalf("insert conflict kind = %q", ci.Kind)
	}
	if len(ci.KeyHash) != 64 || len(ci.ExpectedHash) != 64 {
		t.Fatalf("insert hashes must be hex sha256: %+v", ci)
	}
}

func TestCanonicalColumns(t *testing.T) {
	t.Parallel()

	in := []externalsource.Column{
		{Name: "b", Value: "2"},
		{Name: "a", Value: "1", Raw: true},
	}
	got := canonicalColumns(in)
	if got[0].Name != "a" || got[1].Name != "b" {
		t.Fatalf("columns are not sorted by name: %+v", got)
	}
	if got[0].Value != "31" {
		t.Fatalf("raw value is not hex encoded: %q", got[0].Value)
	}
	// The input slice must not be reordered or modified.
	if in[0].Name != "b" || in[1].Value != "1" {
		t.Fatalf("canonicalColumns mutated its input: %+v", in)
	}
}
