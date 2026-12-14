// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestTiDBToPostgresRoute covers the reverse path: TiDB is the source (a real
// PD+TiKV cluster) and an external PostgreSQL database is the sink. Per the
// COMPATIBILITY reverse contract the target table is created first, then the
// native changefeed (new architecture) writes into it. After a 1024-row
// snapshot and incremental DML the two sides are compared row for row.
func TestTiDBToPostgresRoute(t *testing.T) {
	base := RequireCompose(t)
	cdcBinary := filepath.Join(os.Getenv(envEngine), "cdc")
	if _, err := os.Stat(cdcBinary); err != nil {
		t.Fatalf("%s/cdc: %v (build with make ce_native)", os.Getenv(envEngine), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()

	results := filepath.Join(base.results, "tidb-postgres")
	if err := os.MkdirAll(results, 0o700); err != nil {
		t.Fatalf("create results dir: %v", err)
	}
	tidbComposeFile, err := filepath.Abs("../tidb-source/compose.yaml")
	if err != nil {
		t.Fatalf("resolve tidb-source compose: %v", err)
	}
	source := &Compose{t: t, project: base.project + "-tidbsrc", file: tidbComposeFile, password: base.password, results: results}
	target := &Compose{t: t, project: base.project + "-pgtgt", file: base.file, password: base.password, results: results}
	defer func() {
		_, _ = source.Run(context.Background(), "--profile", "*", "down", "-v")
		_ = target.Down(context.Background())
	}()

	if _, err := source.Run(ctx, "up", "-d", "pd", "tikv", "tidb"); err != nil {
		t.Fatalf("start TiDB source cluster: %v", err)
	}
	if err := target.Up(ctx, nil, "pg"); err != nil {
		t.Fatalf("start postgres target: %v", err)
	}
	if err := WaitTCP(ctx, "127.0.0.1:44000", 5*time.Minute); err != nil {
		t.Fatalf("TiDB source did not accept connections: %v", err)
	}
	pgPort, err := target.Port(ctx, "pg", 5432)
	if err != nil {
		t.Fatalf("resolve postgres port: %v", err)
	}

	tidb, err := sql.Open("mysql", "root:@tcp(127.0.0.1:44000)/?parseTime=false&multiStatements=true")
	if err != nil {
		t.Fatalf("open TiDB: %v", err)
	}
	defer tidb.Close()
	if err := pingUntil(ctx, tidb, 3*time.Minute); err != nil {
		t.Fatalf("TiDB not ready: %v", err)
	}
	pg, err := target.PostgresPort(ctx, pgPort, "ce")
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	defer pg.Close()

	schema := uniqueName("rev_pg")
	orders := schema + ".orders"
	clusterID := strings.ReplaceAll(schema, "_", "-")
	if _, err := tidb.ExecContext(ctx, "CREATE DATABASE "+schema); err != nil {
		t.Fatalf("create source database: %v", err)
	}
	if _, err := tidb.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
		t.Fatalf("create source table: %v", err)
	}
	if err := seedBaseline(ctx, tidb, orders, 1024); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	if _, err := pg.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create target schema: %v", err)
	}
	if _, err := pg.ExecContext(ctx, "CREATE TABLE "+orders+"(id INTEGER PRIMARY KEY, note VARCHAR(32))"); err != nil {
		t.Fatalf("create target table: %v", err)
	}
	pgVersion, err := scalarSQL(ctx, pg, "SELECT version()")
	if err != nil {
		t.Fatalf("read target version: %v", err)
	}
	if !strings.Contains(strings.ToLower(pgVersion), "postgresql") {
		t.Fatalf("target is %q, want PostgreSQL", pgVersion)
	}

	// Snapshot TSO from a transaction. The incremental changefeed starts at
	// this TSO, so the baseline rows come from a historical snapshot loaded
	// into PostgreSQL separately (the reverse contract: pre-built target +
	// native changefeed for changes after the cut).
	tx, err := tidb.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin snapshot txn: %v", err)
	}
	var baseline int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+orders).Scan(&baseline); err != nil {
		t.Fatalf("count snapshot: %v", err)
	}
	var tsoStr string
	if err := tx.QueryRowContext(ctx, "SELECT @@tidb_current_ts").Scan(&tsoStr); err != nil {
		t.Fatalf("read snapshot TSO: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit snapshot txn: %v", err)
	}
	tsoStr = strings.TrimSpace(tsoStr)
	tso, err := strconv.ParseUint(tsoStr, 10, 64)
	if err != nil || tso == 0 {
		t.Fatalf("parse TSO %q: %v", tsoStr, err)
	}
	if baseline != 1024 {
		t.Fatalf("baseline = %d, want 1024", baseline)
	}
	if err := loadSnapshotIntoPostgres(ctx, tidb, pg, orders, tsoStr); err != nil {
		t.Fatalf("load snapshot into postgres: %v", err)
	}

	serverLog := filepath.Join(results, "cdc-server.log")
	serverFile, err := os.Create(serverLog)
	if err != nil {
		t.Fatalf("create cdc log: %v", err)
	}
	defer serverFile.Close()
	server := exec.CommandContext(ctx, cdcBinary, "server", "--newarch",
		"--tz=UTC", "--pd=http://127.0.0.1:42379",
		"--addr=127.0.0.1:48300", "--advertise-addr=127.0.0.1:48300",
		"--cluster-id="+clusterID, "--data-dir="+filepath.Join(results, "cdc-data"),
		"--log-file="+filepath.Join(results, "cdc.log"))
	server.Stdout = serverFile
	server.Stderr = serverFile
	if err := server.Start(); err != nil {
		t.Fatalf("start cdc server: %v", err)
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Wait() }()
	defer func() {
		if server.Process != nil {
			_ = server.Process.Kill()
		}
		select {
		case <-serverDone:
		case <-time.After(20 * time.Second):
		}
	}()

	apiBase := "http://127.0.0.1:48300/api/v2/"
	if err := waitUntil(ctx, 3*time.Minute, func() error {
		var status map[string]any
		return getJSON(apiBase+"status", &status)
	}); err != nil {
		t.Fatalf("cdc server did not become ready: %v", err)
	}

	sinkURI := fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%s/ce?sslmode=disable",
		url.QueryEscape(base.password), pgPort)
	changefeed := map[string]any{
		"changefeed_id": clusterID,
		"start_ts":      tso,
		"sink_uri":      sinkURI,
		"replica_config": map[string]any{
			"filter": map[string]any{"rules": []string{orders}},
		},
	}
	if err := waitUntil(ctx, 2*time.Minute, func() error {
		return postJSON(apiBase+"changefeeds", changefeed)
	}); err != nil {
		t.Fatalf("create changefeed: %v", err)
	}
	if err := waitRows(ctx, pg, "SELECT COUNT(*) FROM "+orders, 1024, 2*time.Minute); err != nil {
		t.Fatalf("baseline snapshot not present in postgres: %v", err)
	}

	if _, err := tidb.ExecContext(ctx, "UPDATE "+orders+" SET note='changed' WHERE id=1"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := tidb.ExecContext(ctx, "DELETE FROM "+orders+" WHERE id=2"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := tidb.ExecContext(ctx, "INSERT INTO "+orders+" VALUES (2000, NULL)"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	for _, probe := range []struct{ query, want string }{
		{"SELECT COUNT(*) FROM " + orders + " WHERE id=1 AND note='changed'", "1"},
		{"SELECT COUNT(*) FROM " + orders + " WHERE id=2", "0"},
		{"SELECT COUNT(*) FROM " + orders + " WHERE id=2000", "1"},
	} {
		if err := waitUntil(ctx, 3*time.Minute, func() error {
			got, err := scalarSQL(ctx, pg, probe.query)
			if err != nil {
				return err
			}
			if got != probe.want {
				return fmt.Errorf("%s => %q, want %q", probe.query, got, probe.want)
			}
			return nil
		}); err != nil {
			t.Fatalf("incremental DML did not reach postgres: %v", err)
		}
	}

	query := "SELECT id, note FROM " + orders + " ORDER BY id"
	summary, err := AssertConsistent("tidb-postgres",
		mustSnapshot(t, ctx, tidb, query, 2),
		mustSnapshot(t, ctx, pg, query, 2))
	if err != nil {
		t.Fatalf("TiDB and PostgreSQL diverged: %v", err)
	}
	report := map[string]any{
		"route": "tidb-postgres", "schema": schema, "baseline_rows": 1024,
		"target_version": pgVersion, "summary": summary,
	}
	body, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(filepath.Join(results, "result.json"), body, 0o600); err != nil {
		t.Fatalf("write report: %v", err)
	}
}


// loadSnapshotIntoPostgres copies the TiDB table at a fixed snapshot TSO into
// the pre-built PostgreSQL target, before the changefeed starts at that TSO.
func loadSnapshotIntoPostgres(ctx context.Context, tidb, pg *sql.DB, table, tso string) error {
	conn, err := tidb.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "SET @@tidb_snapshot='"+tso+"'"); err != nil {
		return fmt.Errorf("set snapshot: %w", err)
	}
	rows, err := conn.QueryContext(ctx, "SELECT id, note FROM "+table+" ORDER BY id")
	if err != nil {
		return err
	}
	type record struct {
		id   int
		note sql.NullString
	}
	var records []record
	for rows.Next() {
		var r record
		if err := rows.Scan(&r.id, &r.note); err != nil {
			rows.Close()
			return err
		}
		records = append(records, r)
	}
	rows.Close()
	readErr := rows.Err()
	// Clear the snapshot on the same pooled connection; otherwise the next
	// write that borrows it fails with "cannot execute write statement when
	// 'tidb_snapshot' is set".
	_, _ = conn.ExecContext(ctx, "SET @@tidb_snapshot=''")
	if readErr != nil {
		return readErr
	}
	tx, err := pg.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO "+table+"(id, note) VALUES($1, $2)")
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, r := range records {
		if _, err := stmt.ExecContext(ctx, r.id, r.note); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func pingUntil(ctx context.Context, db *sql.DB, timeout time.Duration) error {
	return waitUntil(ctx, timeout, func() error { return db.PingContext(ctx) })
}

func getJSON(url string, into any) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(into)
}

func postJSON(url string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s: HTTP %d", url, resp.StatusCode)
	}
	return nil
}
