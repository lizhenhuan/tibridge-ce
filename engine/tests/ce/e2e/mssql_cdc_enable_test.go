// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMSSQLToolEnablesCDCWithoutPreEnable covers the path the Python smoke
// masked: the SQL Server table is NOT pre-enabled for CDC. The engine itself
// must run sp_cdc_enable_db and sp_cdc_enable_table, and tolerate SQL Server
// Agent's startup window (error 14258 "Cannot perform this operation while
// SQLServerAgent is starting"). Before the retry fix this scenario exits 1 as
// soon as the applier tries to enable CDC; after the fix it reaches the target.
//
// It is self-contained on purpose: it only waits for SQL Server to accept
// queries (not for the Agent to be able to add a capture job), then hands the
// CDC setup to the engine, and polls the TiDB target through the lab mysql
// client so it does not need a godror/mssql driver.
func TestMSSQLToolEnablesCDCWithoutPreEnable(t *testing.T) {
	base := RequireCompose(t)
	binary := os.Getenv(envBinary)
	if binary == "" {
		t.Fatalf("%s must point at the cdc-source binary", envBinary)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	results := filepath.Join(base.results, "mssql-cdc-enable")
	if err := os.MkdirAll(results, 0o700); err != nil {
		t.Fatalf("create results dir: %v", err)
	}
	project := &Compose{
		t:        t,
		project:  base.project + "-mssqlcdc",
		file:     base.file,
		password: base.password,
		results:  results,
	}
	defer func() {
		if err := project.Down(context.Background()); err != nil {
			t.Logf("tear down lab: %v", err)
		}
	}()

	if err := project.Up(ctx, []string{"mssql", "tidb"}, "mssql", "tidb", "mysql"); err != nil {
		t.Fatalf("start lab: %v", err)
	}

	// Deliberately only wait for SQL Server to answer queries. We do NOT wait
	// for a capture job to be creatable: that is the agent-startup window the
	// engine must survive on its own.
	if err := waitUntil(ctx, 4*time.Minute, func() error {
		return mssqlExec(ctx, project, "master", "SELECT 1")
	}); err != nil {
		t.Fatalf("SQL Server did not accept queries: %v", err)
	}
	if err := waitUntil(ctx, 4*time.Minute, func() error {
		return mysqlProxyExec(ctx, project, "SELECT 1")
	}); err != nil {
		t.Fatalf("TiDB (via mysql client) did not accept queries: %v", err)
	}

	db := fmt.Sprintf("ce_mssqlcdc_%d", time.Now().UnixNano())
	applier := db
	if err := mssqlExec(ctx, project, "master", fmt.Sprintf("CREATE DATABASE [%s]", db)); err != nil {
		t.Fatalf("create source database: %v", err)
	}
	seed := fmt.Sprintf(
		"ALTER DATABASE [%s] SET ALLOW_SNAPSHOT_ISOLATION ON; "+
			"CREATE TABLE dbo.orders(id int PRIMARY KEY, note varchar(32)); "+
			"INSERT INTO dbo.orders SELECT TOP (1024) ROW_NUMBER() OVER (ORDER BY (SELECT NULL)), 'baseline' "+
			"FROM sys.all_objects a CROSS JOIN sys.all_objects b;", db)
	if err := mssqlExec(ctx, project, db, seed); err != nil {
		t.Fatalf("create and seed source table: %v", err)
	}
	if err := mysqlProxyExec(ctx, project, fmt.Sprintf(
		"CREATE DATABASE %s; CREATE TABLE %s.orders(id INT PRIMARY KEY, note VARCHAR(32));", db, db)); err != nil {
		t.Fatalf("create target table: %v", err)
	}

	mssqlPort, err := project.Port(ctx, "mssql", 1433)
	if err != nil {
		t.Fatalf("resolve mssql port: %v", err)
	}
	tidbPort, err := project.Port(ctx, "tidb", 4000)
	if err != nil {
		t.Fatalf("resolve tidb port: %v", err)
	}

	passwordFile := filepath.Join(results, "mssql.pwd")
	if err := os.WriteFile(passwordFile, []byte(base.password), 0o600); err != nil {
		t.Fatalf("write password file: %v", err)
	}
	mappingFile := filepath.Join(results, "tables.json")
	mapping, err := json.Marshal(map[string]any{
		"tables": []map[string]string{{
			"source":        "dbo.orders",
			"target_schema": db,
			"target_table":  "orders",
		}},
	})
	if err != nil {
		t.Fatalf("marshal mapping: %v", err)
	}
	if err := os.WriteFile(mappingFile, mapping, 0o600); err != nil {
		t.Fatalf("write mapping: %v", err)
	}

	logPath := filepath.Join(results, "capture.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	defer logFile.Close()

	cmd := exec.CommandContext(ctx, binary, "mssql", "sync",
		"--mssql-address", "127.0.0.1:"+mssqlPort,
		"--mssql-database", db,
		"--mssql-user", "sa",
		"--mssql-tls", "skip-verify",
		"--mssql-password-file", passwordFile,
		"--snapshot", "auto",
		"--mapping", mappingFile,
		"--applier-name", applier,
		"--source-id", "mssql:"+applier,
		"--checkpoint-schema", db,
		"--checkpoint-interval", "500ms",
	)
	cmd.Env = append(os.Environ(),
		"MSSQL_APPLIER_SINK_URI=mysql://root:@127.0.0.1:"+tidbPort+"/?time-zone=UTC")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("start cdc-source mssql sync: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	exited := false
	stop := func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		if !exited {
			select {
			case <-done:
			case <-time.After(20 * time.Second):
			}
		}
	}
	defer stop()

	// Wait for the engine to enable CDC and land the snapshot. If the applier
	// exits (the P1 14258 symptom) fail immediately instead of waiting out the
	// whole timeout.
	snapshotDeadline := time.Now().Add(10 * time.Minute)
	for {
		select {
		case err := <-done:
			exited = true
			t.Fatalf("engine exited before the snapshot landed (P1: CDC enable 14258 not retried); log %s: %v", logPath, err)
		default:
		}
		if count, err := mysqlProxyCount(ctx, project, db); err == nil && count >= 1024 {
			break
		}
		if time.Now().After(snapshotDeadline) {
			t.Fatalf("timed out waiting for the 1024-row snapshot; log %s", logPath)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for snapshot: %v", ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}

	// Incremental change after the engine enabled CDC.
	if err := mssqlExec(ctx, project, db,
		"UPDATE dbo.orders SET note='updated' WHERE id=1; INSERT INTO dbo.orders VALUES (2000,'restart');"); err != nil {
		t.Fatalf("apply incremental change: %v", err)
	}
	if err := waitUntil(ctx, 4*time.Minute, func() error {
		note, err := mysqlProxyScalar(ctx, project, fmt.Sprintf("SELECT note FROM %s.orders WHERE id=2000", db))
		if err != nil {
			return err
		}
		if note != "restart" {
			return fmt.Errorf("id=2000 note=%q", note)
		}
		note, err = mysqlProxyScalar(ctx, project, fmt.Sprintf("SELECT note FROM %s.orders WHERE id=1", db))
		if err != nil {
			return err
		}
		if note != "updated" {
			return fmt.Errorf("id=1 note=%q", note)
		}
		return nil
	}); err != nil {
		t.Fatalf("incremental changes did not reach the target: %v", err)
	}

	report := map[string]any{
		"route":         "mssql-tidb-tool-cdc",
		"database":      db,
		"baseline_rows": 1024,
		"checks": []string{
			"engine enabled Change Data Capture itself (no pre-enable)",
			"snapshot 1024 rows landed",
			"incremental update/insert landed",
		},
		"log": logPath,
	}
	body, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(filepath.Join(results, "result.json"), body, 0o600); err != nil {
		t.Fatalf("write report: %v", err)
	}
	t.Logf("mssql tool-enabled CDC route passed; report %s", filepath.Join(results, "result.json"))
}

func waitUntil(ctx context.Context, timeout time.Duration, probe func() error) error {
	return waitUntilEvery(ctx, timeout, 2*time.Second, probe)
}

// waitUntilEvery polls probe every interval. Row counts keep their 500ms
// cadence instead of the 2s service-readiness cadence, so a tight incremental
// deadline is not stretched by a refactor.
func waitUntilEvery(ctx context.Context, timeout, interval time.Duration, probe func() error) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := probe(); err == nil {
			return nil
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
	return last
}

func mssqlExec(ctx context.Context, project *Compose, database, stmt string) error {
	script := `SQLCMDPASSWORD="$MSSQL_SA_PASSWORD" /opt/mssql-tools18/bin/sqlcmd -S localhost -U sa -C -b -d "` +
		database + `" -Q "` + stmt + `"`
	_, err := project.Run(ctx, "exec", "-T", "mssql", "sh", "-c", script)
	return err
}

func mysqlProxyExec(ctx context.Context, project *Compose, stmt string) error {
	_, err := mysqlProxyScalar(ctx, project, stmt)
	return err
}

func mysqlProxyScalar(ctx context.Context, project *Compose, stmt string) (string, error) {
	script := `mysql -htidb -P4000 -uroot -NB -e "` + stmt + `"`
	out, err := project.Run(ctx, "exec", "-T", "mysql", "sh", "-c", script)
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(lines[len(lines)-1]), nil
}

func mysqlProxyCount(ctx context.Context, project *Compose, database string) (int, error) {
	value, err := mysqlProxyScalar(ctx, project, fmt.Sprintf("SELECT COUNT(*) FROM %s.orders", database))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(value)
}
