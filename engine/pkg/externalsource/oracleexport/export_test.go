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

package oracleexport

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pingcap/ticdc/pkg/externalsource/oracledatafile"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func int64ptr(v int64) *int64 { return &v }
func strptr(v string) *string { return &v }

func TestReadDict(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, dir, "dict.json", `{
		"charset": "AL32UTF8",
		"ncharset": "AL16UTF16",
		"tables": [{
			"owner": "APP",
			"name": "ORDERS",
			"objds": [42],
			"stored_columns": [{"name": "ID", "type": "NUMBER"}],
			"table_columns": [{"name": "ID", "type": "NUMBER", "nullable": false}],
			"keys": [{"name": "PK", "primary": true, "columns": ["ID"]}]
		}]
	}`)

	d, err := ReadDict(dir)
	if err != nil {
		t.Fatalf("ReadDict: %v", err)
	}
	if d.Charset != "AL32UTF8" || d.NCharset != "AL16UTF16" {
		t.Fatalf("charsets = %q, %q", d.Charset, d.NCharset)
	}
	tbl, err := d.Table("APP", "ORDERS")
	if err != nil {
		t.Fatalf("Table: %v", err)
	}
	if tbl.Name != "ORDERS" || len(tbl.Objds) != 1 || tbl.Objds[0] != 42 {
		t.Fatalf("table = %+v", tbl)
	}
	if _, err := d.Table("APP", "MISSING"); err == nil {
		t.Fatal("missing table must fail")
	}
}

func TestReadDictErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
	}{
		{"invalid json", `{`},
		{"missing charset", `{"tables": []}`},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFile(t, dir, "dict.json", tt.content)
			if _, err := ReadDict(dir); err == nil {
				t.Fatal("ReadDict accepted invalid input")
			}
		})
	}

	if _, err := ReadDict(t.TempDir()); err == nil {
		t.Fatal("a missing dict.json must fail")
	}
}

func TestDictTableRequiresStructure(t *testing.T) {
	t.Parallel()

	d := &Dict{byName: map[string]*Table{
		"APP.OLD": {Owner: "APP", Name: "OLD"},
	}}
	if _, err := d.Table("APP", "OLD"); err == nil {
		t.Fatal("a table without structure must fail")
	}
}

func TestUnreadable(t *testing.T) {
	t.Parallel()

	yes := "YES"
	base := func() *Table {
		return &Table{
			Objds:  []uint32{1},
			Stored: []StoredColumn{{Name: "ID", Type: "NUMBER"}},
		}
	}

	if got := base().Unreadable(0); got != "" {
		t.Fatalf("readable table = %q", got)
	}

	tests := []struct {
		name string
		edit func(*Table)
		want string
	}{
		{"iot", func(t *Table) { t.Properties.IOT = strptr("YES") }, "index-organized table"},
		{"cluster", func(t *Table) { t.Properties.Cluster = strptr("YES") }, "clustered table"},
		{"temporary", func(t *Table) { t.Properties.Temporary = strptr("Y") }, "temporary table"},
		{"compressed", func(t *Table) { t.Properties.Compressed = strptr("YES") }, "compressed table"},
		{"bigfile", func(t *Table) { t.Properties.Bigfile = strptr("YES") }, "bigfile"},
		{"encrypted", func(t *Table) { t.Properties.Encrypted = strptr("YES") }, "encrypted"},
		{"no segment", func(t *Table) { t.Objds = nil }, "no segment"},
		{"securefile lob", func(t *Table) {
			t.Properties.LOBs = []LOB{{Column: "DOC", Chunk: 8192, Securefile: &yes}}
		}, "SecureFile"},
		{"lob chunk", func(t *Table) {
			t.Properties.LOBs = []LOB{{Column: "DOC", Chunk: 4096}}
		}, "chunks of 4096"},
		{"unsupported type", func(t *Table) {
			t.Stored = []StoredColumn{{Name: "G", Type: "GEOMETRY"}}
		}, "type GEOMETRY"},
		{"default error", func(t *Table) {
			t.Stored[0].DefaultError = "bad default"
		}, "bad default"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tbl := base()
			tt.edit(tbl)
			got := tbl.Unreadable(8192)
			if got == "" {
				t.Fatalf("Unreadable() = empty, want a reason")
			}
			if !contains(got, tt.want) {
				t.Fatalf("Unreadable() = %q, want it to mention %q", got, tt.want)
			}
		})
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestLayoutAndReaderColumns(t *testing.T) {
	t.Parallel()

	tbl := &Table{
		Owner: "APP",
		Name:  "T",
		Objds: []uint32{7},
		Stored: []StoredColumn{
			{Name: "ID", Type: "NUMBER"},
			{Name: "NAME", Type: "VARCHAR2"},
		},
		Columns: []Column{
			{Name: "ID", Type: "NUMBER"},
			{Name: "NAME", Type: "VARCHAR2"},
		},
	}
	layout, visible, err := tbl.Layout()
	if err != nil {
		t.Fatalf("Layout: %v", err)
	}
	if layout.Owner != "APP" || layout.Name != "T" || len(layout.Columns) != 2 {
		t.Fatalf("layout = %+v", layout)
	}
	if len(visible) != 2 || visible[0] != 0 || visible[1] != 1 {
		t.Fatalf("visible = %v", visible)
	}
	names, types := tbl.ReaderColumns()
	if len(names) != 2 || names[0] != "ID" || types[1] != "VARCHAR2" {
		t.Fatalf("ReaderColumns = %v, %v", names, types)
	}

	// A declared column that the rows do not store is an error.
	bad := &Table{Stored: []StoredColumn{{Name: "ID", Type: "NUMBER"}}, Columns: []Column{{Name: "MISSING"}}}
	if _, _, err := bad.Layout(); err == nil {
		t.Fatal("a column outside the row layout must fail")
	}
}

func TestSchemaAndUniqueKeys(t *testing.T) {
	t.Parallel()

	tbl := &Table{
		Columns: []Column{
			{Name: "ID", Type: "NUMBER", Precision: int64ptr(10), Scale: int64ptr(0), Nullable: false},
			{Name: "TENANT", Type: "VARCHAR2", Length: int64ptr(30), Nullable: true},
			{Name: "NAME", Type: "VARCHAR2", CharLength: int64ptr(50), Nullable: false},
		},
		Keys: []Key{
			{Name: "UQ", Primary: false, Columns: []string{"TENANT", "ID"}},
			{Name: "PK", Primary: true, Columns: []string{"ID"}},
			{Name: "UK2", Primary: false, Columns: []string{"NAME"}},
		},
	}
	cols, key := tbl.Schema()
	if len(cols) != 3 {
		t.Fatalf("columns = %+v", cols)
	}
	if cols[0].Precision != 10 || cols[0].Scale != 0 || cols[1].Precision != -1 || cols[1].Scale != -1 {
		t.Fatalf("dictionary defaults were not preserved: %+v", cols)
	}
	if cols[1].DataLength != 30 || cols[2].CharLength != 50 {
		t.Fatalf("lengths = %+v", cols)
	}
	// The first key that is entirely NOT NULL wins; UQ has a nullable column.
	if len(key) != 1 || key[0] != "ID" {
		t.Fatalf("key = %v, want [ID]", key)
	}

	uniq := tbl.UniqueKeys(key)
	var names []string
	for _, u := range uniq {
		names = append(names, u.Name)
	}
	// PK and the chosen key are skipped; the nullable-column unique key remains.
	if len(names) != 2 || names[0] != "UQ" || names[1] != "UK2" {
		t.Fatalf("unique keys = %v", names)
	}
}

func TestReadHandoff(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, dir, "handoff.json", `{"scn": 123, "restart": 120, "database": "ORCL", "dbid": 7, "resetlogs": 1, "time": "t"}`)
	h, err := ReadHandoff(dir)
	if err != nil {
		t.Fatalf("ReadHandoff: %v", err)
	}
	if h.SCN != 123 || h.Restart != 120 || h.Database != "ORCL" || h.DBID != 7 {
		t.Fatalf("handoff = %+v", h)
	}

	writeFile(t, dir, "handoff.json", `{"scn": 0}`)
	if _, err := ReadHandoff(dir); err == nil {
		t.Fatal("an empty SCN must fail")
	}

	writeFile(t, dir, "handoff.json", `{`)
	if _, err := ReadHandoff(dir); err == nil {
		t.Fatal("malformed handoff must fail")
	}
	if _, err := ReadHandoff(t.TempDir()); err == nil {
		t.Fatal("a missing handoff.json must fail")
	}
}

func TestCopies(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, dir, "manifest.json", `{"files":[
		{"name":"system01.dbf","read_only":true},
		{"name":"/other/path/users01.dbf","read_only":true}
	]}`)
	files, readOnly, err := Copies(dir)
	if err != nil {
		t.Fatalf("Copies: %v", err)
	}
	if !readOnly {
		t.Fatal("all read-only copies must be reported read-only")
	}
	if len(files) != 2 {
		t.Fatalf("files = %v", files)
	}
	if files[0] != filepath.Join(dir, "system01.dbf") {
		t.Fatalf("file 0 = %q", files[0])
	}
	// A manifest path never escapes the export directory.
	if files[1] != filepath.Join(dir, "users01.dbf") {
		t.Fatalf("file 1 = %q", files[1])
	}

	writeFile(t, dir, "manifest.json", `{"files":[{"name":"a.dbf","read_only":false}]}`)
	if _, readOnly, err := Copies(dir); err != nil || readOnly {
		t.Fatalf("mixed copies: readOnly=%v err=%v", readOnly, err)
	}

	writeFile(t, dir, "manifest.json", `{"files":[]}`)
	if _, _, err := Copies(dir); err == nil {
		t.Fatal("an empty manifest must fail")
	}
}

func TestPendingCounts(t *testing.T) {
	t.Parallel()

	t1 := &oracledatafile.Table{Owner: "APP", Name: "T1"}
	t2 := &oracledatafile.Table{Owner: "APP", Name: "T2"}
	pending := []oracledatafile.Pending{
		{Table: t1, Kind: oracledatafile.Uncommitted},
		{Table: t1, Kind: oracledatafile.Uncommitted},
		{Table: t1, Kind: oracledatafile.Broken},
		{Table: t2, Kind: oracledatafile.UncommittedDelete},
	}
	got := PendingCounts(pending)
	// Keys sort lexically: "APP.T1 broken chain", "APP.T1 uncommitted",
	// "APP.T2 uncommitted delete".
	want := "APP.T1 broken chain: 1, APP.T1 uncommitted: 2, APP.T2 uncommitted delete: 1"
	if got != want {
		t.Fatalf("PendingCounts = %q, want %q", got, want)
	}
	if PendingCounts(nil) != "" {
		t.Fatalf("PendingCounts(nil) = %q", PendingCounts(nil))
	}
}

func TestCheckBlockSCN(t *testing.T) {
	t.Parallel()

	set := &oracledatafile.Set{Files: []*oracledatafile.File{
		{Header: oracledatafile.Header{CheckpointSCN: 100}},
		{Header: oracledatafile.Header{CheckpointSCN: 50, FuzzySCN: 150}},
	}}
	if err := CheckBlockSCN(set, 150); err != nil {
		t.Fatalf("a block at the limit must pass: %v", err)
	}
	if err := CheckBlockSCN(set, 100); err != nil {
		t.Fatalf("an older block must pass: %v", err)
	}
	if err := CheckBlockSCN(set, 151); err == nil {
		t.Fatal("a block newer than the headers must fail")
	}
}

func TestRefuseViewExport(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := RefuseViewExport(dir); err != nil {
		t.Fatalf("a plain export must pass: %v", err)
	}
	writeFile(t, dir, "view.json", `{}`)
	if err := RefuseViewExport(dir); err == nil {
		t.Fatal("a view export must be refused")
	}
}
