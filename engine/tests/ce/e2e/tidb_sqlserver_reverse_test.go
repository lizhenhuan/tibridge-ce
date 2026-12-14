// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestTiDBToSQLServerRoute covers the reverse path into SQL Server: TiDB is the
// source (real PD+TiKV cluster), SQL Server is the pre-built sink. The baseline
// is loaded from a fixed snapshot TSO and the native changefeed carries the
// incremental DML; both sides are compared row for row through the Go drivers.
func TestTiDBToSQLServerRoute(t *testing.T) {
	base := RequireCompose(t)
	cdcBinary := filepath.Join(os.Getenv(envEngine), "cdc")
	if _, err := os.Stat(cdcBinary); err != nil {
		t.Fatalf("%s/cdc: %v (build with make ce_native)", os.Getenv(envEngine), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()

	results := filepath.Join(base.results, "tidb-mssql")
	if err := os.MkdirAll(results, 0o700); err != nil {
		t.Fatalf("create results dir: %v", err)
	}
	tidbComposeFile, err := filepath.Abs("../tidb-source/compose.yaml")
	if err != nil {
		t.Fatalf("resolve tidb-source compose: %v", err)
	}
	source := &Compose{t: t, project: base.project + "-tidbsrc", file: tidbComposeFile, password: base.password, results: results}
	target := &Compose{t: t, project: base.project + "-mstgt", file: base.file, password: base.password, results: results}
	defer func() {
		_, _ = source.Run(context.Background(), "--profile", "*", "down", "-v")
		_ = target.Down(context.Background())
	}()

	// up -d only starts containers; readiness for the PD/TiKV/TiDB stack is
	// waited explicitly below (WaitTCP 44000 + TiDB ping).
	if _, err := source.Run(ctx, "up", "-d", "pd", "tikv", "tidb"); err != nil {
		t.Fatalf("start TiDB source cluster: %v", err)
	}
	if err := target.Up(ctx, []string{"mssql"}, "mssql"); err != nil {
		t.Fatalf("start SQL Server target: %v", err)
	}
	if err := WaitTCP(ctx, "127.0.0.1:44000", 5*time.Minute); err != nil {
		t.Fatalf("TiDB source did not accept connections: %v", err)
	}
	mssqlPort, err := target.Port(ctx, "mssql", 1433)
	if err != nil {
		t.Fatalf("resolve mssql port: %v", err)
	}

	tidb, err := sql.Open("mysql", "root:@tcp(127.0.0.1:44000)/?parseTime=false&multiStatements=true")
	if err != nil {
		t.Fatalf("open TiDB: %v", err)
	}
	defer tidb.Close()
	if err := pingUntil(ctx, tidb, 3*time.Minute); err != nil {
		t.Fatalf("TiDB not ready: %v", err)
	}

	schema := uniqueName("rev_ms")
	// cdc --cluster-id accepts [A-Za-z0-9-]+ only (no underscore), so derive
	// a hyphenated id from the schema.
	clusterID := strings.ReplaceAll(schema, "_", "-")
	dbName := "revms_" + randomHex(4) // crypto/rand, no nanosecond collisions
	admin, err := target.MSSQLPort(ctx, mssqlPort, "master")
	if err != nil {
		t.Fatalf("connect mssql master: %v", err)
	}
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE ["+dbName+"]"); err != nil {
		admin.Close()
		t.Fatalf("create mssql database: %v", err)
	}
	admin.Close()
	ms, err := target.MSSQLPort(ctx, mssqlPort, dbName)
	if err != nil {
		t.Fatalf("connect mssql target: %v", err)
	}
	defer ms.Close()
	msVersion, err := scalarSQL(ctx, ms, "SELECT @@VERSION")
	if err != nil {
		t.Fatalf("read target version: %v", err)
	}
	if !strings.Contains(msVersion, "SQL Server") {
		t.Fatalf("target is %q, want SQL Server", msVersion)
	}

	orders := schema + ".orders"
	if _, err := tidb.ExecContext(ctx, "CREATE DATABASE "+schema); err != nil {
		t.Fatalf("create source database: %v", err)
	}
	if _, err := tidb.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
		t.Fatalf("create source table: %v", err)
	}
	if err := seedBaseline(ctx, tidb, orders, 1024); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	if _, err := ms.ExecContext(ctx, "CREATE SCHEMA ["+schema+"]"); err != nil {
		t.Fatalf("create target schema: %v", err)
	}
	if _, err := ms.ExecContext(ctx, "CREATE TABLE ["+schema+"].[orders](id INT PRIMARY KEY, note NVARCHAR(64))"); err != nil {
		t.Fatalf("create target table: %v", err)
	}

	// Fixed snapshot TSO; baseline goes in from the snapshot, changefeed starts
	// at the same TSO for changes after the cut.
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
	if err := loadSnapshotIntoMSSQL(ctx, tidb, ms, orders, "["+schema+"].[orders]", tsoStr); err != nil {
		t.Fatalf("load snapshot into SQL Server: %v", err)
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

	u := url.URL{
		Scheme:   "sqlserver",
		User:     url.UserPassword("sa", base.password),
		Host:     "127.0.0.1:" + mssqlPort,
		RawQuery: "database=" + url.QueryEscape(dbName) + "&encrypt=disable&time-zone=UTC",
	}
	changefeed := map[string]any{
		"changefeed_id": clusterID,
		"start_ts":      tso,
		"sink_uri":      u.String(),
		"replica_config": map[string]any{
			"filter": map[string]any{"rules": []string{orders}},
		},
	}
	if err := waitUntil(ctx, 2*time.Minute, func() error {
		return postJSON(apiBase+"changefeeds", changefeed)
	}); err != nil {
		t.Fatalf("create changefeed: %v", err)
	}
	targetTable := "[" + schema + "].[orders]"
	if err := waitRows(ctx, ms, "SELECT COUNT(*) FROM "+targetTable, 1024, 2*time.Minute); err != nil {
		t.Fatalf("baseline snapshot not present in SQL Server: %v", err)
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
		{"SELECT COUNT(*) FROM " + targetTable + " WHERE id=1 AND note='changed'", "1"},
		{"SELECT COUNT(*) FROM " + targetTable + " WHERE id=2", "0"},
		{"SELECT COUNT(*) FROM " + targetTable + " WHERE id=2000", "1"},
	} {
		if err := waitUntil(ctx, 3*time.Minute, func() error {
			got, err := scalarSQL(ctx, ms, probe.query)
			if err != nil {
				return err
			}
			if got != probe.want {
				return fmt.Errorf("%s => %q, want %q", probe.query, got, probe.want)
			}
			return nil
		}); err != nil {
			t.Fatalf("incremental DML did not reach SQL Server: %v", err)
		}
	}

	summary, err := AssertConsistent("tidb-mssql",
		mustSnapshot(t, ctx, tidb, "SELECT id, note FROM "+orders+" ORDER BY id", 2),
		mustSnapshot(t, ctx, ms, "SELECT id, note FROM "+targetTable+" ORDER BY id", 2))
	if err != nil {
		t.Fatalf("TiDB and SQL Server diverged: %v", err)
	}
	report := map[string]any{
		"route": "tidb-mssql", "schema": schema, "database": dbName,
		"baseline_rows": 1024, "target_version": msVersion, "summary": summary,
	}
	body, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(filepath.Join(results, "result.json"), body, 0o600); err != nil {
		t.Fatalf("write report: %v", err)
	}
}

// loadSnapshotIntoMSSQL copies the TiDB table at a fixed snapshot TSO into the
// pre-built SQL Server target before the changefeed starts at that TSO.
func loadSnapshotIntoMSSQL(ctx context.Context, tidb, ms *sql.DB, tidbTable, mssqlTable, tso string) error {
	conn, err := tidb.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "SET @@tidb_snapshot='"+tso+"'"); err != nil {
		return fmt.Errorf("set snapshot: %w", err)
	}
	rows, err := conn.QueryContext(ctx, "SELECT id, note FROM "+tidbTable+" ORDER BY id")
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
	_, _ = conn.ExecContext(ctx, "SET @@tidb_snapshot=''")
	if readErr != nil {
		return readErr
	}
	// go-mssqldb (via database/sql) rejects both positional and sql.Named
	// arguments here ("expected 0 arguments"), so the baseline is inserted in
	// literal batches. Single quotes are doubled per T-SQL, and backslash or
	// statement separators are rejected outright rather than concatenated.
	const batch = 100
	for start := 0; start < len(records); start += batch {
		end := start + batch
		if end > len(records) {
			end = len(records)
		}
		values := make([]string, 0, end-start)
		for _, r := range records[start:end] {
			note := "NULL"
			if r.note.Valid {
				if strings.ContainsAny(r.note.String, "\\;") {
					return fmt.Errorf("unsupported character in baseline note %q", r.note.String)
				}
				note = "'" + strings.ReplaceAll(r.note.String, "'", "''") + "'"
			}
			values = append(values, fmt.Sprintf("(%d, %s)", r.id, note))
		}
		if _, err := ms.ExecContext(ctx, "INSERT INTO "+mssqlTable+"(id, note) VALUES "+strings.Join(values, ",")); err != nil {
			return err
		}
	}
	return nil
}
