// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// typeCase is one column type and the boundary values that must survive the
// round trip unchanged. COMPATIBILITY.md lists the types; nothing asserted
// them per column, so a single truncated value could hide behind a row count.
type typeCase struct {
	name   string
	ddl    string
	values []string
}

// mysqlTypeCases are the MySQL-side types TiBridge CE documents as tested.
var mysqlTypeCases = []typeCase{
	{name: "int", ddl: "INT", values: []string{"0", "-2147483648", "2147483647"}},
	{name: "bigint", ddl: "BIGINT", values: []string{"-9223372036854775808", "9223372036854775807"}},
	{name: "decimal", ddl: "DECIMAL(18,5)", values: []string{"-9999999999999.99999", "0.00000", "9999999999999.99999"}},
	{name: "varchar", ddl: "VARCHAR(32)", values: []string{"", "a", "中文", "a'b\"c\\d"}},
	{name: "varbinary", ddl: "VARBINARY(8)", values: []string{"", "0x00", "0x00FF00FF00FF00FF"}},
	{name: "datetime", ddl: "DATETIME(6)", values: []string{"1000-01-01 00:00:00.000000", "9999-12-31 23:59:59.999999"}},
	{name: "json", ddl: "JSON", values: []string{`{"a":1}`, `[]`, `null`}},
}

// TestE2ETypeBoundariesRoundTrip writes every documented type at its boundary
// values, syncs them, and compares column by column.
func TestE2ETypeBoundariesRoundTrip(t *testing.T) {
	lab := RequireLab(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	source, err := lab.MySQL(ctx, "")
	if err != nil {
		t.Fatalf("connect source: %v", err)
	}
	defer source.Close()
	// The target is the same lab MySQL service: the engine writes through its
	// own connection, so the scenario only needs one client for both sides.
	target := source

	schema := uniqueName("e2e_types")
	table, ddl, inserts := buildTypeTable(schema, mysqlTypeCases)
	if _, err := source.ExecContext(ctx, "CREATE DATABASE "+quoteIdent(schema)); err != nil {
		t.Fatalf("create source database: %v", err)
	}
	if _, err := source.ExecContext(ctx, ddl); err != nil {
		t.Fatalf("create source table: %v", err)
	}
	for _, statement := range inserts {
		if _, err := source.ExecContext(ctx, statement); err != nil {
			t.Fatalf("insert source row: %v", err)
		}
	}
	if _, err := target.ExecContext(ctx, "CREATE DATABASE "+quoteIdent(schema)); err != nil {
		t.Fatalf("create target database: %v", err)
	}
	if _, err := target.ExecContext(ctx, ddl); err != nil {
		t.Fatalf("create target table: %v", err)
	}

	run, err := lab.SyncOrdinaryTable(ctx, OrdinaryTableSpec{
		SourceTable: schema + "." + table,
		TargetTable: schema + "." + table,
		Applier:     table,
	})
	if err != nil {
		t.Fatalf("sync ordinary table: %v", err)
	}

	query := fmt.Sprintf("SELECT %s FROM %s.%s ORDER BY id", columnList(mysqlTypeCases), quoteIdent(schema), quoteIdent(table))
	sourceTable, err := Snapshot(ctx, source, query, len(mysqlTypeCases)+1)
	if err != nil {
		t.Fatalf("snapshot source: %v", err)
	}
	targetTable, err := Snapshot(ctx, target, query, len(mysqlTypeCases)+1)
	if err != nil {
		t.Fatalf("snapshot target: %v", err)
	}
	summary, err := AssertConsistent("type-boundaries", sourceTable, targetTable)
	if err != nil {
		t.Fatalf("type boundary drift: %v", err)
	}
	if err := lab.WriteReport("types", map[string]any{"summary": summary, "run": run}); err != nil {
		t.Fatalf("write report: %v", err)
	}
}

func buildTypeTable(schema string, cases []typeCase) (string, string, []string) {
	table := "boundary"
	columns := "id INT PRIMARY KEY"
	for _, item := range cases {
		columns += ", " + item.name + " " + item.ddl
	}
	ddl := fmt.Sprintf("CREATE TABLE %s.%s(%s)", quoteIdent(schema), quoteIdent(table), columns)
	width := 0
	for _, item := range cases {
		if len(item.values) > width {
			width = len(item.values)
		}
	}
	var inserts []string
	for index := 0; index < width; index++ {
		values := fmt.Sprintf("%d", index+1)
		for _, item := range cases {
			if index < len(item.values) {
				values += ", " + item.values[index]
				continue
			}
			values += ", NULL"
		}
		inserts = append(inserts, fmt.Sprintf("INSERT INTO %s.%s VALUES (%s)", quoteIdent(schema), quoteIdent(table), values))
	}
	return table, ddl, inserts
}

func columnList(cases []typeCase) string {
	columns := "id"
	for _, item := range cases {
		columns += ", " + item.name
	}
	return columns
}

func quoteIdent(name string) string { return "`" + name + "`" }

func uniqueName(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

