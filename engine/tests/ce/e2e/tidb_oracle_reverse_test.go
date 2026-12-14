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

	_ "github.com/sijms/go-ora/v2"
)

// TestTiDBToOracleRoute covers the reverse path into Oracle Free: TiDB is the
// source (real PD+TiKV cluster), Oracle is the pre-built sink. The sink folds
// identifiers to upper case, so the target schema is the upper-case source
// schema and must be an Oracle user. The baseline is loaded from a fixed
// snapshot TSO; the native changefeed carries the incremental DML; both sides
// are compared row for row through the Go drivers.
func TestTiDBToOracleRoute(t *testing.T) {
	base := RequireCompose(t)
	cdcBinary := filepath.Join(os.Getenv(envEngine), "cdc")
	if _, err := os.Stat(cdcBinary); err != nil {
		t.Fatalf("%s/cdc: %v (build with make ce_native)", os.Getenv(envEngine), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()

	results := filepath.Join(base.results, "tidb-oracle")
	if err := os.MkdirAll(results, 0o700); err != nil {
		t.Fatalf("create results dir: %v", err)
	}
	tidbComposeFile, err := filepath.Abs("../tidb-source/compose.yaml")
	if err != nil {
		t.Fatalf("resolve tidb-source compose: %v", err)
	}
	source := &Compose{t: t, project: base.project + "-tidbsrc", file: tidbComposeFile, password: base.password, results: results}
	target := &Compose{t: t, project: base.project + "-oratgt", file: base.file, password: base.password, results: results}
	defer func() {
		_, _ = source.Run(context.Background(), "--profile", "*", "down", "-v")
		_ = target.Down(context.Background())
	}()

	if _, err := source.Run(ctx, "up", "-d", "pd", "tikv", "tidb"); err != nil {
		t.Fatalf("start TiDB source cluster: %v", err)
	}
	if err := target.Up(ctx, []string{"oracle"}, "oracle"); err != nil {
		t.Fatalf("start Oracle target: %v", err)
	}
	if err := WaitTCP(ctx, "127.0.0.1:44000", 5*time.Minute); err != nil {
		t.Fatalf("TiDB source did not accept connections: %v", err)
	}
	oraclePort, err := target.Port(ctx, "oracle", 1521)
	if err != nil {
		t.Fatalf("resolve oracle port: %v", err)
	}

	tidb, err := sql.Open("mysql", "root:@tcp(127.0.0.1:44000)/?parseTime=false&multiStatements=true")
	if err != nil {
		t.Fatalf("open TiDB: %v", err)
	}
	defer tidb.Close()
	if err := pingUntil(ctx, tidb, 3*time.Minute); err != nil {
		t.Fatalf("TiDB not ready: %v", err)
	}

	schema := uniqueName("rev_ora")
	upper := strings.ToUpper(schema)
	clusterID := strings.ReplaceAll(schema, "_", "-")
	capturePassword := randomHex(8)

	// Create the target account (the schema is the user) in the PDB and grant
	// the privileges the sink needs for persistence and identity checks.
	script := "whenever oserror exit failure\nwhenever sqlerror exit failure rollback\n" +
		"alter session set container=FREEPDB1;\n" +
		fmt.Sprintf(`create user %s identified by "%s" quota unlimited on users;
grant create session, create table, create sequence to %s;
grant select_catalog_role to %s;`, upper, capturePassword, upper, upper) + "\nexit\n"
	if _, err := target.RunStdin(ctx, 10*time.Minute, script, "exec", "-T", "oracle", "sqlplus", "-s", "/ as sysdba"); err != nil {
		t.Fatalf("create Oracle target user: %v", err)
	}

	u := url.URL{Scheme: "oracle", User: url.UserPassword(upper, capturePassword), Host: "127.0.0.1:" + oraclePort, Path: "/FREEPDB1"}
	oracle, err := sql.Open("oracle", u.String())
	if err != nil {
		t.Fatalf("open Oracle: %v", err)
	}
	defer oracle.Close()
	if err := pingUntil(ctx, oracle, 3*time.Minute); err != nil {
		t.Fatalf("Oracle target not ready: %v", err)
	}
	oracleVersion, err := scalarSQL(ctx, oracle, "SELECT banner FROM v$version")
	if err != nil {
		t.Fatalf("read Oracle version: %v", err)
	}
	if !strings.Contains(oracleVersion, "Oracle") {
		t.Fatalf("target version %q does not look like Oracle", oracleVersion)
	}
	targetTable := `"` + upper + `"."ORDERS"`
	if _, err := oracle.ExecContext(ctx, "CREATE TABLE "+targetTable+`("ID" NUMBER(10,0) PRIMARY KEY, "NOTE" VARCHAR2(32 CHAR))`); err != nil {
		t.Fatalf("create target table: %v", err)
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
	if err := loadSnapshotIntoOracle(ctx, tidb, oracle, orders, targetTable, tsoStr); err != nil {
		t.Fatalf("load snapshot into Oracle: %v", err)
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

	sink := u
	sink.RawQuery = "oracle-strict=true"
	changefeed := map[string]any{
		"changefeed_id": clusterID,
		"start_ts":      tso,
		"sink_uri":      sink.String(),
		"replica_config": map[string]any{
			"filter": map[string]any{"rules": []string{orders}},
		},
	}
	if err := waitUntil(ctx, 2*time.Minute, func() error {
		return postJSON(apiBase+"changefeeds", changefeed)
	}); err != nil {
		t.Fatalf("create changefeed: %v", err)
	}
	if err := waitScalar(ctx, oracle, "SELECT COUNT(*) FROM "+targetTable, "1024", 3*time.Minute); err != nil {
		t.Fatalf("baseline snapshot not present in Oracle: %v", err)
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
		{"SELECT COUNT(*) FROM " + targetTable + ` WHERE "ID"=1 AND "NOTE"='changed'`, "1"},
		{"SELECT COUNT(*) FROM " + targetTable + ` WHERE "ID"=2`, "0"},
		{"SELECT COUNT(*) FROM " + targetTable + ` WHERE "ID"=2000`, "1"},
	} {
		if err := waitScalar(ctx, oracle, probe.query, probe.want, 3*time.Minute); err != nil {
			t.Fatalf("incremental DML did not reach Oracle: %v", err)
		}
	}

	summary, err := AssertConsistent("tidb-oracle",
		mustSnapshot(t, ctx, tidb, "SELECT id AS ID, note AS NOTE FROM "+orders+" ORDER BY id", 2),
		mustSnapshot(t, ctx, oracle, `SELECT "ID", "NOTE" FROM `+targetTable+` ORDER BY "ID"`, 2))
	if err != nil {
		t.Fatalf("TiDB and Oracle diverged: %v", err)
	}
	report := map[string]any{
		"route": "tidb-oracle", "schema": schema, "user": upper,
		"baseline_rows": 1024, "target_version": oracleVersion, "summary": summary,
	}
	body, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(filepath.Join(results, "result.json"), body, 0o600); err != nil {
		t.Fatalf("write report: %v", err)
	}
}

// waitScalar polls query until its single value equals want.
func waitScalar(ctx context.Context, db *sql.DB, query, want string, timeout time.Duration) error {
	return waitUntil(ctx, timeout, func() error {
		got, err := scalarSQL(ctx, db, query)
		if err != nil {
			return err
		}
		if strings.TrimSpace(got) != want {
			return fmt.Errorf("%s => %q, want %q", query, strings.TrimSpace(got), want)
		}
		return nil
	})
}

// loadSnapshotIntoOracle copies the TiDB table at a fixed snapshot TSO into the
// pre-built Oracle target before the changefeed starts at that TSO.
func loadSnapshotIntoOracle(ctx context.Context, tidb, oracle *sql.DB, tidbTable, oracleTable, tso string) error {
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
	const batch = 50
	for start := 0; start < len(records); start += batch {
		end := start + batch
		if end > len(records) {
			end = len(records)
		}
		var stmt strings.Builder
		stmt.WriteString("INSERT ALL")
		for _, r := range records[start:end] {
			note := "NULL"
			if r.note.Valid {
				note = "'" + strings.ReplaceAll(r.note.String, "'", "''") + "'"
			}
			fmt.Fprintf(&stmt, ` INTO %s("ID", "NOTE") VALUES (%d, %s)`, oracleTable, r.id, note)
		}
		stmt.WriteString(" SELECT 1 FROM DUAL")
		if _, err := oracle.ExecContext(ctx, stmt.String()); err != nil {
			return err
		}
	}
	return nil
}
