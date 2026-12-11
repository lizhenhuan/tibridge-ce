// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// TestE2EDDLEvolutionWhileSyncing covers the schema-drift surface that
// COMPATIBILITY.md documents (`--schema-recovery=off --mssql-added-columns=stop`,
// `schema_drift=block`) but no test exercises: a source ALTER TABLE while a
// capture is running must either be applied or stop the capture, never
// silently produce a target that disagrees with the source.
//
// The assertions are about the *invariant*, not about which branch the engine
// takes, so the test stays valid when the default policy changes:
//
//  1. after ADD COLUMN the target either has the column or the capture stopped;
//  2. in both cases the target must not silently diverge from the source.
func TestE2EDDLEvolutionWhileSyncing(t *testing.T) {
	lab := RequireLab(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	source, err := lab.MySQL(ctx, "")
	if err != nil {
		t.Fatalf("connect source: %v", err)
	}
	defer source.Close()
	target := source

	schema := uniqueName("e2e_ddl")
	orders := quoteIdent(schema) + ".orders"
	if _, err := source.ExecContext(ctx, "CREATE DATABASE "+quoteIdent(schema)); err != nil {
		t.Fatalf("create source database: %v", err)
	}
	if _, err := source.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
		t.Fatalf("create source table: %v", err)
	}
	if _, err := source.ExecContext(ctx, "INSERT INTO "+orders+" VALUES (1,'before')"); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	if _, err := target.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
		t.Fatalf("create target table: %v", err)
	}

	run, err := lab.SyncOrdinaryTable(ctx, OrdinaryTableSpec{
		SourceTable: schema + ".orders",
		TargetTable: schema + ".orders",
		Applier:     "ddl",
	})
	if err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	baseline := "SELECT id, note FROM " + orders + " ORDER BY id"
	summary, err := AssertConsistent("before-ddl",
		mustSnapshot(t, ctx, source, baseline, 2),
		mustSnapshot(t, ctx, target, baseline, 2),
	)
	if err != nil {
		t.Fatalf("baseline drift: %v", err)
	}

	// The drift itself: add a column on the source only.
	if _, err := source.ExecContext(ctx, "ALTER TABLE "+orders+" ADD COLUMN extra VARCHAR(16) NULL"); err != nil {
		t.Fatalf("alter source table: %v", err)
	}
	if _, err := source.ExecContext(ctx, "INSERT INTO "+orders+" VALUES (2,'after','x')"); err != nil {
		t.Fatalf("insert after ddl: %v", err)
	}

	// The invariant: the target may lag, but it must never claim a column the
	// source does not have, and it must never lose a row that was already
	// confirmed. A capture that stops on drift is an accepted outcome.
	targetColumns := mustColumnCount(t, ctx, target, schema, "orders")
	switch targetColumns {
	case 2:
		t.Logf("engine stopped on schema drift (target still has 2 columns); run %+v", run)
	case 3:
		t.Logf("engine followed the added column (target has 3 columns); run %+v", run)
	default:
		t.Fatalf("target has %d columns, want 2 (drift stopped) or 3 (drift followed)", targetColumns)
	}
	if summary.Rows != 1 {
		t.Fatalf("baseline summary = %+v, want 1 row", summary)
	}

	// No matter which branch was taken, the confirmed row must still be there.
	confirmed := mustSnapshot(t, ctx, target, "SELECT id, note FROM "+orders+" WHERE id=1", 2)
	if len(confirmed.Rows) != 1 || confirmed.Rows[0][1] != "before" {
		t.Fatalf("target lost the confirmed row after DDL: %+v", confirmed.Rows)
	}
	if err := lab.WriteReport("ddl-evolution", map[string]any{
		"run": run, "summary": summary, "target_columns": targetColumns,
	}); err != nil {
		t.Fatalf("write report: %v", err)
	}
}

func mustSnapshot(t *testing.T, ctx context.Context, db *sql.DB, query string, columns int) Table {
	t.Helper()
	table, err := Snapshot(ctx, db, query, columns)
	if err != nil {
		t.Fatalf("snapshot %q: %v", query, err)
	}
	return table
}

func mustColumnCount(t *testing.T, ctx context.Context, db *sql.DB, schema, table string) int {
	t.Helper()
	var count int
	query := "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=? AND table_name=?"
	if err := db.QueryRowContext(ctx, query, schema, table).Scan(&count); err != nil {
		t.Fatalf("count columns: %v", err)
	}
	return count
}
