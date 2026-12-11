// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestSmokeWebMySQLToTiDB ports web/tests/ce/mysql_tidb_smoke.py to Go. It
// drives the Web control plane against a MySQL -> TiDB fixture and asserts the
// full user-visible lifecycle: login, create without a license, full copy,
// incremental DML, pause/resume, drift detection, repair, and an independent
// row-for-row check.
//
// The Python script compared a handful of rows; this one compares both tables
// in full, so a repair that "succeeds" while writing the wrong value fails.
func TestSmokeWebMySQLToTiDB(t *testing.T) {
	lab := RequireCompose(t)
	if os.Getenv(envWeb) == "" {
		t.Skip("set " + envWeb + " to the tibridge-web binary built by `make web`")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()

	project := Compose{
		t:        t,
		project:  lab.project + "-web",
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
	if err := project.Up(ctx, []string{"tidb"}, "mysql", "tidb"); err != nil {
		t.Fatalf("start lab: %v", err)
	}
	mysqlPort, err := project.Port(ctx, "mysql", 3306)
	if err != nil {
		t.Fatalf("resolve MySQL port: %v", err)
	}
	tidbPort, err := project.Port(ctx, "tidb", 4000)
	if err != nil {
		t.Fatalf("resolve TiDB port: %v", err)
	}
	if err := WaitTCP(ctx, "127.0.0.1:"+mysqlPort, 5*time.Minute); err != nil {
		t.Fatalf("MySQL did not accept connections: %v", err)
	}
	if err := WaitTCP(ctx, "127.0.0.1:"+tidbPort, 5*time.Minute); err != nil {
		t.Fatalf("TiDB did not accept connections: %v", err)
	}

	source, err := project.MySQLPort(ctx, mysqlPort, "")
	if err != nil {
		t.Fatalf("connect MySQL: %v", err)
	}
	defer source.Close()
	target, err := project.MySQLPort(ctx, tidbPort, "")
	if err != nil {
		t.Fatalf("connect TiDB: %v", err)
	}
	defer target.Close()

	schema := uniqueName("smoke_web")
	orders := quoteIdent(schema) + ".orders"
	for _, db := range []*sql.DB{source, target} {
		if _, err := db.ExecContext(ctx, "CREATE DATABASE "+quoteIdent(schema)); err != nil {
			t.Fatalf("create database: %v", err)
		}
		if _, err := db.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	if err := seedBaseline(ctx, source, orders, 32); err != nil {
		t.Fatalf("seed source: %v", err)
	}

	base, stop, err := startWebServer(ctx, &project)
	if err != nil {
		t.Fatalf("start web: %v", err)
	}
	defer stop()
	client := newAPIClient(base, "admin123")
	if err := client.Login(ctx); err != nil {
		t.Fatalf("login: %v", err)
	}
	task, err := client.CreateTask(ctx, map[string]any{
		"id":           schema,
		"name":         "CE lab table",
		"engine":       "mysql",
		"capture_mode": "snapshot",
		"source":       map[string]string{"address": "127.0.0.1:" + mysqlPort, "user": "root", "password": lab.password},
		"target":       map[string]string{"address": "127.0.0.1:" + tidbPort, "user": "root"},
		"objects": []map[string]string{{
			"source": schema + ".orders", "kind": "table",
			"target_schema": schema, "target_table": "orders",
		}},
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	defer func() { _ = client.Post(ctx, "/api/ticdc/tasks/"+task+"/stop", nil) }()

	if err := client.Post(ctx, "/api/ticdc/tasks/"+task+"/start", nil); err != nil {
		t.Fatalf("start task: %v", err)
	}
	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+orders, 32, 5*time.Minute); err != nil {
		t.Fatalf("full copy did not land: %v", err)
	}

	// Incremental DML through the Web-managed capture.
	if _, err := source.ExecContext(ctx, "UPDATE "+orders+" SET note='changed' WHERE id=1"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := source.ExecContext(ctx, "DELETE FROM "+orders+" WHERE id=2"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := source.ExecContext(ctx, "INSERT INTO "+orders+" VALUES (99, NULL)"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+orders, 32, 2*time.Minute); err != nil {
		t.Fatalf("incremental DML did not converge: %v", err)
	}

	// Pause, write on the source, resume, and catch up.
	if err := client.Post(ctx, "/api/ticdc/tasks/"+task+"/pause", nil); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if err := client.WaitState(ctx, task, "paused", 2*time.Minute); err != nil {
		t.Fatalf("pause did not settle: %v", err)
	}
	if _, err := source.ExecContext(ctx, "INSERT INTO "+orders+" VALUES (100,'resume')"); err != nil {
		t.Fatalf("insert while paused: %v", err)
	}
	if err := client.Post(ctx, "/api/ticdc/tasks/"+task+"/resume", nil); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+orders, 33, 5*time.Minute); err != nil {
		t.Fatalf("resume did not catch up: %v", err)
	}

	// Drift, detect, repair, recheck.
	if err := client.Post(ctx, "/api/ticdc/tasks/"+task+"/pause", nil); err != nil {
		t.Fatalf("second pause: %v", err)
	}
	if err := client.WaitState(ctx, task, "paused", 2*time.Minute); err != nil {
		t.Fatalf("second pause did not settle: %v", err)
	}
	if _, err := target.ExecContext(ctx, "DELETE FROM "+orders+" WHERE id=1"); err != nil {
		t.Fatalf("inject delete drift: %v", err)
	}
	if _, err := target.ExecContext(ctx, "UPDATE "+orders+" SET note='wrong' WHERE id=100"); err != nil {
		t.Fatalf("inject update drift: %v", err)
	}
	if err := client.Post(ctx, "/api/ticdc/tasks/"+task+"/compare", nil); err != nil {
		t.Fatalf("compare: %v", err)
	}
	if err := client.WaitCompare(ctx, task, "different", 5*time.Minute); err != nil {
		t.Fatalf("drift not detected: %v", err)
	}
	if err := client.Post(ctx, "/api/ticdc/tasks/"+task+"/repair", nil); err != nil {
		t.Fatalf("repair: %v", err)
	}
	if err := client.WaitCompare(ctx, task, "repaired", 5*time.Minute); err != nil {
		t.Fatalf("repair did not complete: %v", err)
	}
	if err := client.Post(ctx, "/api/ticdc/tasks/"+task+"/compare", nil); err != nil {
		t.Fatalf("recheck: %v", err)
	}
	if err := client.WaitCompare(ctx, task, "equal", 5*time.Minute); err != nil {
		t.Fatalf("recheck did not confirm equality: %v", err)
	}

	query := "SELECT id, note FROM " + orders + " ORDER BY id"
	summary, err := AssertConsistent("web-repair",
		mustSnapshot(t, ctx, source, query, 2),
		mustSnapshot(t, ctx, target, query, 2),
	)
	if err != nil {
		t.Fatalf("target diverged after repair: %v", err)
	}
	if err := project.WriteReport("smoke-web", map[string]any{
		"route": "web-mysql-tidb", "task": task, "summary": summary,
	}); err != nil {
		t.Fatalf("write report: %v", err)
	}
}

// startWebServer launches the Web binary with an empty SQLite metadata store on
// a free loopback port and waits for /api/health.
func startWebServer(ctx context.Context, lab *Compose) (string, func(), error) {
	lab.t.Helper()
	webBinary := os.Getenv(envWeb)
	if webBinary == "" {
		return "", nil, fmt.Errorf("%s must point at the tibridge-web binary", envWeb)
	}
	engineDir := os.Getenv(envEngine)
	if engineDir == "" {
		return "", nil, fmt.Errorf("%s must point at the engine bin/ce directory", envEngine)
	}
	dataDir := filepath.Join(lab.results, "web-data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", nil, err
	}
	port, err := freePort()
	if err != nil {
		return "", nil, err
	}
	logFile, err := os.Create(filepath.Join(lab.results, "web.log"))
	if err != nil {
		return "", nil, err
	}
	command := exec.CommandContext(ctx, webBinary,
		"-addr", fmt.Sprintf("127.0.0.1:%d", port),
		"-disable-captcha",
		"-ui-dir", filepath.Join(lab.results, "no-ui"),
	)
	command.Env = append(os.Environ(),
		"DBNGINX_WEB_TICDC_BINARY="+filepath.Join(engineDir, "cdc"),
		"DBNGINX_WEB_TICDC_DATA_DIR="+dataDir,
		"INITIAL_ADMIN_USERNAME=admin",
		"INITIAL_ADMIN_PASSWORD=admin123",
	)
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		logFile.Close()
		return "", nil, err
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	stop := func() {
		if command.Process != nil {
			_ = command.Process.Kill()
		}
		_ = command.Wait()
		logFile.Close()
	}
	if err := WaitTCP(ctx, fmt.Sprintf("127.0.0.1:%d", port), 60*time.Second); err != nil {
		stop()
		return "", nil, fmt.Errorf("web did not listen: %w", err)
	}
	return base, stop, nil
}

