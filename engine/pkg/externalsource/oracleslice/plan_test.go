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

package oracleslice

import (
	"reflect"
	"testing"
)

func TestQuoteAndQualifiedName(t *testing.T) {
	t.Parallel()

	if got := quote("APP"); got != `"APP"` {
		t.Fatalf("quote = %q", got)
	}
	if got := quote(`a"b`); got != `"a""b"` {
		t.Fatalf("quote must double embedded quotes, got %q", got)
	}
	if got := QualifiedName("APP", "ORDERS"); got != `"APP"."ORDERS"` {
		t.Fatalf("QualifiedName = %q", got)
	}
}

func TestKind(t *testing.T) {
	t.Parallel()

	tests := []struct {
		dataType string
		want     string
	}{
		{"NUMBER", "NUMBER"},
		{"number", "NUMBER"},
		{"FLOAT", "NUMBER"},
		{"INTEGER", "NUMBER"},
		{"BINARY_DOUBLE", "NUMBER"},
		{"BINARY_FLOAT", "NUMBER"},
		{"VARCHAR2", "TEXT"},
		{"NVARCHAR2", "TEXT"},
		{"CHAR", "TEXT"},
		{"NCHAR", "TEXT"},
		{"DATE", "DATE"},
		{"TIMESTAMP", "TIMESTAMP"},
		{"TIMESTAMP(6)", "TIMESTAMP"},
		{"TIMESTAMP(9) WITH TIME ZONE", ""},
		{"TIMESTAMP WITH LOCAL TIME ZONE", ""},
		{"CLOB", ""},
		{"BLOB", ""},
		{"RAW", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := kind(tt.dataType); got != tt.want {
			t.Fatalf("kind(%q) = %q, want %q", tt.dataType, got, tt.want)
		}
	}
}

func TestParamAndBoundExpr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		typ       string
		param     string
		boundExpr string
	}{
		{"NUMBER", "TO_NUMBER(:1)", "TO_CHAR(col, 'TM9', 'NLS_NUMERIC_CHARACTERS=''.,''')"},
		{"DATE", "TO_DATE(:1, 'YYYY-MM-DD HH24:MI:SS')", "TO_CHAR(col, 'YYYY-MM-DD HH24:MI:SS')"},
		{"TIMESTAMP", "TO_TIMESTAMP(:1, 'YYYY-MM-DD HH24:MI:SS.FF9')", "TO_CHAR(col, 'YYYY-MM-DD HH24:MI:SS.FF9')"},
		{"TEXT", ":1", "col"},
	}
	for _, tt := range tests {
		if got := param(tt.typ, 1); got != tt.param {
			t.Fatalf("param(%q,1) = %q, want %q", tt.typ, got, tt.param)
		}
		if got := boundExpr(tt.typ, "col"); got != tt.boundExpr {
			t.Fatalf("boundExpr(%q,col) = %q, want %q", tt.typ, got, tt.boundExpr)
		}
	}
	if got := param("NUMBER", 7); got != "TO_NUMBER(:7)" {
		t.Fatalf("param binds its index, got %q", got)
	}
}

func TestRelation(t *testing.T) {
	t.Parallel()

	named := Request{Owner: "APP", Name: "ORDERS"}
	if got := named.relation(); got != `"APP"."ORDERS"` {
		t.Fatalf("named relation = %q", got)
	}

	query := Request{Query: "SELECT * FROM T WHERE 1 = 0", BoundMarker: "/*HINT*/"}
	// The bound marker is replaced by a tautology so the query reads whole.
	if got := query.relation(); got != "(SELECT * FROM T WHERE 1 = 0\n) VCDC_SLICE" {
		t.Fatalf("query relation = %q", got)
	}

	noMarker := Request{Query: "SELECT * FROM T"}
	if got := noMarker.relation(); got != "(SELECT * FROM T\n) VCDC_SLICE" {
		t.Fatalf("query relation without marker = %q", got)
	}
}

func TestRangeRelation(t *testing.T) {
	t.Parallel()

	// Named object: the predicate is appended as a WHERE clause.
	named := Request{Owner: "APP", Name: "T", BoundColumn: "ID"}
	from, where := named.rangeRelation("ID", `"ID" >= :1`)
	if from != `"APP"."T"` || where != ` WHERE "ID" >= :1` {
		t.Fatalf("named range relation = (%q,%q)", from, where)
	}

	// Frozen query with a bound marker: the predicate replaces the marker in
	// the bound column, so the outer query stays inline.
	q := Request{
		Query:           "SELECT * FROM T WHERE /*BOUND*/",
		BoundMarker:     "/*BOUND*/",
		BoundColumn:     "ID",
		BoundExpression: "F(ID)",
	}
	from, where = q.rangeRelation("ID", `"ID" >= :1 AND "ID" < :2`)
	wantFrom := `(SELECT * FROM T WHERE (F(ID) >= :1 AND F(ID) < :2)` + "\n) VCDC_SLICE"
	if from != wantFrom || where != "" {
		t.Fatalf("bound query = (%q,%q), want (%q,\"\")", from, where, wantFrom)
	}

	// A different column of the same query keeps the WHERE form.
	from, where = q.rangeRelation("NAME", `"NAME" >= :1`)
	if from != "(SELECT * FROM T WHERE 1 = 1\n) VCDC_SLICE" || where != ` WHERE "NAME" >= :1` {
		t.Fatalf("unbound column = (%q,%q)", from, where)
	}
}

func TestCandidatesOrderAndDedup(t *testing.T) {
	t.Parallel()

	r := Request{
		Candidates: []string{"name", "ID"},
		Columns: []Column{
			{Name: "ID", DataType: "NUMBER", Nullable: false},
			{Name: "NAME", DataType: "VARCHAR2", Nullable: false},
			{Name: "NOTE", DataType: "CLOB", Nullable: true},
			{Name: "AMOUNT", DataType: "NUMBER", Nullable: true},
			{Name: "CREATED", DataType: "DATE", Nullable: false},
		},
	}
	got := r.candidates()
	var names []string
	for _, c := range got {
		names = append(names, c.Name)
	}
	// Requested first, then non-nullable bounded columns, then nullable ones;
	// CLOB has no bounded kind and is skipped entirely.
	want := []string{"NAME", "ID", "CREATED", "AMOUNT"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("candidates = %v, want %v", names, want)
	}
}

func TestCandidatesBoundsCount(t *testing.T) {
	t.Parallel()

	r := Request{}
	for i := 0; i < maxExplains+5; i++ {
		r.Columns = append(r.Columns, Column{Name: string(rune('A' + i)), DataType: "NUMBER"})
	}
	if got := len(r.candidates()); got != maxExplains {
		t.Fatalf("candidates = %d, want %d", got, maxExplains)
	}
}

func TestPlanSlices(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		plan Plan
		want int
	}{
		{"no bounds", Plan{}, 1},
		{"two bounds", Plan{Bounds: []string{"a", "b"}}, 3},
		{"null slice", Plan{Bounds: []string{"a"}, Null: true}, 3},
	}
	for _, tt := range tests {
		if got := tt.plan.Slices(); got != tt.want {
			t.Fatalf("%s: Slices = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestPlanRange(t *testing.T) {
	t.Parallel()

	p := Plan{Column: "ID", Type: "TEXT", Bounds: []string{"b", "d"}, Null: true}

	tests := []struct {
		i      int
		lo     string
		hasLo  bool
		hi     string
		hasHi  bool
		isNull bool
	}{
		{0, "", false, "b", true, false},
		{1, "b", true, "d", true, false},
		{2, "d", true, "", false, false},
		{3, "", false, "", false, true},
	}
	for _, tt := range tests {
		lo, hasLo, hi, hasHi, null := p.Range(tt.i)
		if lo != tt.lo || hasLo != tt.hasLo || hi != tt.hi || hasHi != tt.hasHi || null != tt.isNull {
			t.Fatalf("Range(%d) = (%q,%v,%q,%v,%v), want (%q,%v,%q,%v,%v)",
				tt.i, lo, hasLo, hi, hasHi, null, tt.lo, tt.hasLo, tt.hi, tt.hasHi, tt.isNull)
		}
	}
}

func TestPlanWhere(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		plan     Plan
		i, first int
		where    string
		args     []string
	}{
		{
			name:  "no bounds reads non null",
			plan:  Plan{Column: "ID", Type: "TEXT"},
			i:     0,
			first: 1,
			where: `"ID" IS NOT NULL`,
			args:  nil,
		},
		{
			name:  "first slice",
			plan:  Plan{Column: "ID", Type: "TEXT", Bounds: []string{"b", "d"}},
			i:     0,
			first: 1,
			where: `"ID" < :1`,
			args:  []string{"b"},
		},
		{
			name:  "middle slice",
			plan:  Plan{Column: "ID", Type: "NUMBER", Bounds: []string{"b", "d"}},
			i:     1,
			first: 3,
			where: `"ID" >= TO_NUMBER(:3) AND "ID" < TO_NUMBER(:4)`,
			args:  []string{"b", "d"},
		},
		{
			name:  "last slice",
			plan:  Plan{Column: "ID", Type: "TEXT", Bounds: []string{"b", "d"}},
			i:     2,
			first: 5,
			where: `"ID" >= :5`,
			args:  []string{"d"},
		},
		{
			name:  "null slice",
			plan:  Plan{Column: "ID", Type: "TEXT", Bounds: []string{"b", "d"}, Null: true},
			i:     3,
			first: 1,
			where: `"ID" IS NULL`,
			args:  nil,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			where, args := tt.plan.Where(tt.i, tt.first)
			if where != tt.where || !reflect.DeepEqual(args, tt.args) {
				t.Fatalf("Where(%d,%d) = (%q,%v), want (%q,%v)", tt.i, tt.first, where, args, tt.where, tt.args)
			}
		})
	}
}

func TestPlanPageWhere(t *testing.T) {
	t.Parallel()

	p := Plan{Column: "ID", Type: "TEXT"}
	tests := []struct {
		name      string
		lo        string
		hasLo     bool
		after     bool
		end       string
		first     int
		wantWhere string
		wantArgs  []string
	}{
		{
			name:      "first page has only an upper bound",
			lo:        "",
			hasLo:     false,
			end:       "z",
			first:     1,
			wantWhere: `"ID" <= :1`,
			wantArgs:  []string{"z"},
		},
		{
			name:      "following page includes lo",
			lo:        "a",
			hasLo:     true,
			end:       "z",
			first:     2,
			wantWhere: `"ID" >= :2 AND "ID" <= :3`,
			wantArgs:  []string{"a", "z"},
		},
		{
			name:      "following page excludes lo",
			lo:        "a",
			hasLo:     true,
			after:     true,
			end:       "z",
			first:     4,
			wantWhere: `"ID" > :4 AND "ID" <= :5`,
			wantArgs:  []string{"a", "z"},
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			where, args := p.PageWhere(tt.lo, tt.hasLo, tt.after, tt.end, tt.first)
			if where != tt.wantWhere || !reflect.DeepEqual(args, tt.wantArgs) {
				t.Fatalf("PageWhere = (%q,%v), want (%q,%v)", where, args, tt.wantWhere, tt.wantArgs)
			}
		})
	}
}

func TestPlanKey(t *testing.T) {
	t.Parallel()

	var nilPlan *Plan
	if got := nilPlan.Key(); got != "whole" {
		t.Fatalf("nil plan key = %q", got)
	}

	a := &Plan{Column: "ID", Type: "NUMBER", Null: true, Bounds: []string{"1", "2"}}
	b := &Plan{Column: "ID", Type: "NUMBER", Null: true, Bounds: []string{"1", "2"}}
	if a.Key() != b.Key() {
		t.Fatal("equal plans must have equal keys")
	}
	c := &Plan{Column: "ID", Type: "NUMBER", Null: false, Bounds: []string{"1", "2"}}
	if a.Key() == c.Key() {
		t.Fatal("plans that differ only in Null must have different keys")
	}
}
