// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// TestSmokeTiDBSource ports engine/tests/ce/tidb-source/smoke.py to Go: a TiDB
// source replicates to a MySQL sink through one snapshot TSO and the native
// changefeed.
//
// The Python script asserted row counts and a handful of values. This one also
// compares the two tables row for row, so a duplicated or dropped row cannot
// hide behind a matching count.
func TestSmokeTiDBSource(t *testing.T) {
	lab := RequireCompose(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()

	project := Compose{
		t:        t,
		project:  lab.project + "-tidb-source",
		file:     lab.file,
		password: lab.password,
		results:  lab.results,
	}
	defer func() {
		if t.Failed() {
			t.Logf("lab logs kept in %s", project.results)
			return
		}
		if err := project.Down(ctx); err != nil {
			t.Logf("tear down lab: %v", err)
		}
	}()
	if err := project.Up(ctx, []string{"tidb"}, "tidb", "mysql"); err != nil {
		t.Fatalf("start lab: %v", err)
	}
	tidbPort, err := project.Port(ctx, "tidb", 4000)
	if err != nil {
		t.Fatalf("resolve TiDB port: %v", err)
	}
	mysqlPort, err := project.Port(ctx, "mysql", 3306)
	if err != nil {
		t.Fatalf("resolve MySQL port: %v", err)
	}
	if err := WaitTCP(ctx, "127.0.0.1:"+tidbPort, 5*time.Minute); err != nil {
		t.Fatalf("TiDB did not accept connections: %v", err)
	}
	if err := WaitTCP(ctx, "127.0.0.1:"+mysqlPort, 5*time.Minute); err != nil {
		t.Fatalf("MySQL did not accept connections: %v", err)
	}

	source, err := project.MySQLPort(ctx, tidbPort, "")
	if err != nil {
		t.Fatalf("connect TiDB: %v", err)
	}
	defer source.Close()
	target, err := project.MySQLPort(ctx, mysqlPort, "")
	if err != nil {
		t.Fatalf("connect MySQL: %v", err)
	}
	defer target.Close()

	schema := uniqueName("smoke_tidbsrc")
	orders := quoteIdent(schema) + ".orders"
	for _, db := range []*sql.DB{source, target} {
		if _, err := db.ExecContext(ctx, "CREATE DATABASE "+quoteIdent(schema)); err != nil {
			t.Fatalf("create database: %v", err)
		}
		if _, err := db.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	if err := seedBaseline(ctx, source, orders, 1024); err != nil {
		t.Fatalf("seed TiDB source: %v", err)
	}

	run, err := syncTiDBSource(ctx, &project, schema, "smoke")
	if err != nil {
		t.Fatalf("TiDB source sync: %v", err)
	}
	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+orders, 1024, 10*time.Minute); err != nil {
		t.Fatalf("full copy did not land: %v", err)
	}

	// Incremental: the native changefeed must carry the same DML the ordinary
	// routes carry.
	if _, err := source.ExecContext(ctx, "UPDATE "+orders+" SET note='changed' WHERE id=1"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := source.ExecContext(ctx, "DELETE FROM "+orders+" WHERE id=2"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := source.ExecContext(ctx, "INSERT INTO "+orders+" VALUES (2000, NULL)"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+orders, 1024, 2*time.Minute); err != nil {
		t.Fatalf("incremental DML did not converge: %v", err)
	}

	query := "SELECT id, note FROM " + orders + " ORDER BY id"
	summary, err := AssertConsistent("tidb-source",
		mustSnapshot(t, ctx, source, query, 2),
		mustSnapshot(t, ctx, target, query, 2),
	)
	if err != nil {
		t.Fatalf("TiDB source diverged from MySQL sink: %v", err)
	}
	if err := project.WriteReport("smoke-tidb-source", map[string]any{
		"route": "tidb-mysql", "summary": summary, "run": run,
	}); err != nil {
		t.Fatalf("write report: %v", err)
	}
}
