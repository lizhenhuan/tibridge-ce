// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOracleToTiDBRoute covers Oracle Free -> TiDB end to end: it prepares the
// disposable instance (ARCHIVELOG, a capture user, a seeded table with full
// supplemental logging), starts `cdc-source oracle sync` into the real TiDB
// 4000 endpoint, applies incremental DML, and finally compares source and
// target with `cdc-source oracle sync-cmp` (exit 0 == row-for-row equal).
//
// Oracle has no pure-Go client in this repo, so the fixture and the row-level
// check go through the engine itself instead of adding godror/cgo.
func TestOracleToTiDBRoute(t *testing.T) {
	base := RequireCompose(t)
	binary := os.Getenv(envBinary)
	if binary == "" {
		t.Fatalf("%s must point at the cdc-source binary", envBinary)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()

	results := filepath.Join(base.results, "oracle-tidb")
	if err := os.MkdirAll(results, 0o700); err != nil {
		t.Fatalf("create results dir: %v", err)
	}
	project := &Compose{t: t, project: base.project + "-oracle", file: base.file, password: base.password, results: results}
	defer func() { _ = project.Down(context.Background()) }()

	if err := project.Up(ctx, []string{"oracle", "tidb"}, "oracle", "tidb", "mysql"); err != nil {
		t.Fatalf("start lab: %v", err)
	}
	oraclePort, err := project.Port(ctx, "oracle", 1521)
	if err != nil {
		t.Fatalf("resolve oracle port: %v", err)
	}
	tidbPort, err := project.Port(ctx, "tidb", 4000)
	if err != nil {
		t.Fatalf("resolve tidb port: %v", err)
	}

	// Short identifiers: Oracle caps identifiers at 30 bytes, and C##<owner>
	// must fit too. Random bytes keep parallel subtests from colliding, which a
	// truncated nanosecond could in theory.
	schema := "ora_" + randomHex(4)
	owner := strings.ToUpper(schema)
	user := "C##" + owner
	capturePassword := randomHex(8)

	oracleSQL := func(pdb bool, stmt string) (string, error) {
		script := "whenever oserror exit failure\nwhenever sqlerror exit failure rollback\n" +
			"set echo off verify off pagesize 0 feedback off heading off define off\n"
		if pdb {
			script += "alter session set container=FREEPDB1;\n"
		}
		script += stmt + "\nexit\n"
		return project.RunStdin(ctx, 10*time.Minute, script, "exec", "-T", "oracle", "sqlplus", "-s", "/ as sysdba")
	}
	oracleMust := func(pdb bool, stmt string) string {
		t.Helper()
		out, err := oracleSQL(pdb, stmt)
		if err != nil {
			t.Fatalf("oracle sql %q: %v", stmt, err)
		}
		return strings.TrimSpace(out)
	}

	if mode := oracleMust(false, "select log_mode||'/'||supplemental_log_data_min||'/'||force_logging from v$database;"); !strings.Contains(mode, "ARCHIVELOG/YES/YES") {
		t.Logf("enabling ARCHIVELOG/force logging (current %q)", mode)
		oracleMust(false, "shutdown immediate\nstartup mount\nalter database archivelog;\n"+
			"alter database open;\nalter database add supplemental log data;\nalter database force logging;")
	}

	oracleMust(false, fmt.Sprintf(`create user %s identified by "%s" container=all;
grant create session, set container, logmining, select any transaction, flashback any table, select any table, select_catalog_role to %s container=all;
grant execute on sys.dbms_logmnr to %s container=all;
grant select on sys.v_$logmnr_contents to %s container=all;
grant select on sys.v_$logmnr_logs to %s container=all;`, user, capturePassword, user, user, user, user))
	oracleMust(true, fmt.Sprintf(`create user %s no authentication quota unlimited on users;
create table %s.ORDERS(id number(9) primary key, note varchar2(32));
alter table %s.ORDERS add supplemental log data (all) columns;
insert into %s.ORDERS select level,'baseline' from dual connect by level <= 1024;
commit;`, owner, owner, owner, owner))

	// Target on the real TiDB endpoint (root has no password there).
	if err := mysqlProxyExec(ctx, project, fmt.Sprintf(
		"CREATE DATABASE %s; CREATE TABLE %s.orders(id INT PRIMARY KEY, note VARCHAR(32));", schema, schema)); err != nil {
		t.Fatalf("create target: %v", err)
	}
	targetVersion, err := mysqlProxyScalar(ctx, project, "SELECT VERSION()")
	if err != nil {
		t.Fatalf("read target version: %v", err)
	}
	if !strings.Contains(targetVersion, "TiDB") {
		t.Fatalf("target is %q, want TiDB", targetVersion)
	}

	captureFile := filepath.Join(results, "oracle.pwd")
	if err := os.WriteFile(captureFile, []byte(capturePassword), 0o600); err != nil {
		t.Fatalf("write oracle password: %v", err)
	}
	mappingFile := filepath.Join(results, "tables.json")
	mapping, _ := json.Marshal(map[string]any{"tables": []map[string]string{{
		"source":        "FREEPDB1." + owner + ".ORDERS",
		"target_schema": schema,
		"target_table":  "orders",
	}}})
	if err := os.WriteFile(mappingFile, mapping, 0o600); err != nil {
		t.Fatalf("write mapping: %v", err)
	}

	logPath := filepath.Join(results, "sync-oracle.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create log: %v", err)
	}
	defer logFile.Close()
	oracleArgs := []string{"--oracle-address", "127.0.0.1:" + oraclePort,
		"--oracle-service", "FREE", "--oracle-pdb", "FREEPDB1",
		"--oracle-user", user, "--oracle-password-file", captureFile,
		"--mapping", mappingFile}
	cmd := exec.CommandContext(ctx, binary, append([]string{"oracle", "sync",
		"--source", "logminer", "--oracle-flashback", "on",
		"--applier-name", "smoke", "--source-id", "oracle:smoke",
		"--checkpoint-schema", schema, "--checkpoint-interval", "500ms"}, oracleArgs...)...)
	cmd.Env = append(os.Environ(), "ORACLE_APPLIER_SINK_URI=mysql://root:@127.0.0.1:"+tidbPort+"/?time-zone=UTC")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("start oracle sync: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	exited := false
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		if !exited {
			select {
			case <-done:
			case <-time.After(20 * time.Second):
			}
		}
	}()

	deadline := time.Now().Add(15 * time.Minute)
	for {
		select {
		case err := <-done:
			exited = true
			t.Fatalf("oracle applier exited before the snapshot landed; log %s: %v", logPath, err)
		default:
		}
		if count, err := mysqlProxyScalar(ctx, project, fmt.Sprintf("SELECT COUNT(*) FROM %s.orders", schema)); err == nil && count == "1024" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("oracle snapshot did not land; log %s", logPath)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("oracle snapshot wait: %v", ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}

	oracleMust(true, fmt.Sprintf("update %s.ORDERS set note='updated' where id=1;\n"+
		"delete from %s.ORDERS where id=2;\n"+
		"insert into %s.ORDERS values (2000,null);\ncommit;", owner, owner, owner))
	for _, probe := range []struct{ query, want string }{
		{fmt.Sprintf("SELECT COUNT(*) FROM %s.orders WHERE id=1 AND note='updated'", schema), "1"},
		{fmt.Sprintf("SELECT COUNT(*) FROM %s.orders WHERE id=2", schema), "0"},
		{fmt.Sprintf("SELECT COUNT(*) FROM %s.orders WHERE id=2000", schema), "1"},
	} {
		if err := waitUntil(ctx, 3*time.Minute, func() error {
			got, err := mysqlProxyScalar(ctx, project, probe.query)
			if err != nil {
				return err
			}
			if got != probe.want {
				return fmt.Errorf("%s => %s, want %s", probe.query, got, probe.want)
			}
			return nil
		}); err != nil {
			t.Fatalf("incremental DML did not reach TiDB: %v", err)
		}
	}

	// Row-for-row compare through the engine itself (no Go Oracle driver).
	emptyPW := filepath.Join(results, "tidb.pwd")
	if err := os.WriteFile(emptyPW, nil, 0o600); err != nil {
		t.Fatalf("write tidb password: %v", err)
	}
	compareArgs := append([]string{"oracle", "sync-cmp",
		"--tidb-address", "127.0.0.1:" + tidbPort,
		"--tidb-user", "root", "--tidb-password-file", emptyPW,
		"--output-dir", filepath.Join(results, "compare"), "--recheck", "0"}, oracleArgs...)
	if out, err := exec.CommandContext(ctx, binary, compareArgs...).CombinedOutput(); err != nil {
		t.Fatalf("oracle sync-cmp reported a difference: %v\n%s", err, string(out))
	}

	report := map[string]any{
		"route": "oracle-tidb", "schema": schema, "baseline_rows": 1024,
		"target_version": targetVersion,
		"checks": []string{
			"ARCHIVELOG + supplemental logging prepared",
			"snapshot 1024 rows landed in TiDB",
			"incremental update/delete/insert landed",
			"oracle sync-cmp reports source == target",
		},
		"log": logPath,
	}
	body, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(filepath.Join(results, "result.json"), body, 0o600); err != nil {
		t.Fatalf("write report: %v", err)
	}
	t.Logf("oracle->tidb route passed; report %s", filepath.Join(results, "result.json"))
}

// randomHex returns n random bytes as hex, so identifiers of parallel subtests
// stay unique without relying on a truncated clock.
func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
