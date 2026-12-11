// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestE2ECrashRestartKeepsTargetExact is the assertion the Python smoke script
// never made: after SIGKILL and resume, the target must reproduce the source
// row for row, with no duplicate key and no lost row.
//
// The Python script killed the capture and then only checked that a handful of
// rows existed. A resumed capture that re-applies the last transaction, or
// skips it, passes that check. This one does not.
func TestE2ECrashRestartKeepsTargetExact(t *testing.T) {
	lab := RequireLab(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	source, err := lab.MySQL(ctx, "")
	if err != nil {
		t.Fatalf("connect source: %v", err)
	}
	defer source.Close()
	target := source

	schema := uniqueName("e2e_crash")
	orders := quoteIdent(schema) + ".orders"
	if _, err := source.ExecContext(ctx, "CREATE DATABASE "+quoteIdent(schema)); err != nil {
		t.Fatalf("create source database: %v", err)
	}
	if _, err := source.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
		t.Fatalf("create source table: %v", err)
	}
	if _, err := source.ExecContext(ctx, "INSERT INTO "+orders+" SELECT seq, 'baseline' FROM (SELECT 1 seq UNION SELECT 2 UNION SELECT 3 UNION SELECT 4) t"); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	if _, err := target.ExecContext(ctx, "CREATE TABLE "+orders+"(id INT PRIMARY KEY, note VARCHAR(32))"); err != nil {
		t.Fatalf("create target table: %v", err)
	}

	// Start the capture in the background so it can be killed mid-flight.
	passwordFile := filepath.Join(lab.results, "password")
	if err := os.WriteFile(passwordFile, []byte(lab.password), 0o600); err != nil {
		t.Fatalf("write password file: %v", err)
	}
	mapping := filepath.Join(lab.results, "mapping-crash.json")
	if err := os.WriteFile(mapping, []byte(fmt.Sprintf(
		`{"tables":[{"source":%q,"target_schema":%q,"target_table":"orders"}]}`,
		schema+".orders", schema,
	)), 0o600); err != nil {
		t.Fatalf("write mapping: %v", err)
	}
	sourcePort, err := lab.Port(ctx, "mysql", 3306)
	if err != nil {
		t.Fatalf("resolve source port: %v", err)
	}
	logPath := filepath.Join(lab.results, "crash-capture.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create capture log: %v", err)
	}
	defer logFile.Close()
	capture := exec.CommandContext(ctx, lab.binary, "mysql", "sync",
		"--mysql-address", "127.0.0.1:"+sourcePort,
		"--mysql-user", "root",
		"--mysql-password-file", passwordFile,
		"--mysql-consistent-snapshot",
		"--mapping", mapping,
		"--applier-name", "crash",
		"--source-id", "mysql:crash",
		"--checkpoint-schema", schema,
		"--checkpoint-interval", "200ms",
	)
	mysqlPort, err := lab.Port(ctx, "mysql", 3306)
	if err != nil {
		t.Fatalf("resolve target port: %v", err)
	}
	capture.Env = append(os.Environ(), "MYSQL_APPLIER_SINK_URI="+
		fmt.Sprintf("mysql://root:%s@127.0.0.1:%s/?time-zone=UTC", lab.password, mysqlPort))
	capture.Stdout = logFile
	capture.Stderr = logFile
	if err := capture.Start(); err != nil {
		t.Fatalf("start capture: %v", err)
	}

	// Wait for the baseline to land, then kill the capture mid-stream.
	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+orders, 4, 2*time.Minute); err != nil {
		_ = capture.Process.Kill()
		t.Fatalf("baseline did not land: %v (log %s)", err, logPath)
	}
	if _, err := source.ExecContext(ctx, "INSERT INTO "+orders+" VALUES (5,'in-flight')"); err != nil {
		t.Fatalf("insert in-flight row: %v", err)
	}
	if err := capture.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatalf("SIGKILL capture: %v", err)
	}
	_ = capture.Wait()

	// Resume must catch up without duplicating or dropping anything.
	resume, err := lab.SyncOrdinaryTable(ctx, OrdinaryTableSpec{
		SourceTable: schema + ".orders",
		TargetTable: schema + ".orders",
		Applier:     "crash",
	})
	if err != nil {
		t.Fatalf("resume sync: %v", err)
	}
	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+orders, 5, 2*time.Minute); err != nil {
		t.Fatalf("resume did not catch up: %v (log %s)", err, logPath)
	}

	query := "SELECT id, note FROM " + orders + " ORDER BY id"
	sourceTable := mustSnapshot(t, ctx, source, query, 2)
	targetTable := mustSnapshot(t, ctx, target, query, 2)
	summary, err := AssertConsistent("after-crash-restart", sourceTable, targetTable)
	if err != nil {
		t.Fatalf("target diverged after crash restart: %v", err)
	}
	if err := AssertNoDuplicateKeys("after-crash-restart", targetTable); err != nil {
		t.Fatalf("duplicate key after restart: %v", err)
	}
	checkpoints, err := checkpointSequence(ctx, target, schema, "crash")
	if err != nil {
		t.Fatalf("read checkpoints: %v", err)
	}
	if err := AssertMonotonicCheckpoint("after-crash-restart", checkpoints); err != nil {
		t.Fatalf("checkpoint regressed: %v", err)
	}
	if err := lab.WriteReport("crash-restart", map[string]any{
		"summary": summary, "resume": resume, "checkpoints": checkpoints,
	}); err != nil {
		t.Fatalf("write report: %v", err)
	}
}

func waitRows(ctx context.Context, db *sql.DB, query string, want int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last int
	for time.Now().Before(deadline) {
		if err := db.QueryRowContext(ctx, query).Scan(&last); err != nil {
			return err
		}
		if last == want {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return fmt.Errorf("timed out waiting for %d rows, last saw %d", want, last)
}

// checkpointSequence reads the commit_seq column the engine persists, so the
// resume path can be checked for a backwards move.
func checkpointSequence(ctx context.Context, db *sql.DB, schema, applier string) ([]uint64, error) {
	query := "SELECT commit_seq FROM " + quoteIdent(schema) + ".external_source_checkpoint WHERE applier_name=? ORDER BY commit_seq"
	rows, err := db.QueryContext(ctx, query, applier)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sequence []uint64
	for rows.Next() {
		var raw sql.NullString
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if !raw.Valid || strings.TrimSpace(raw.String) == "" {
			continue
		}
		value, err := strconv.ParseUint(strings.TrimSpace(raw.String), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("commit_seq %q: %w", raw.String, err)
		}
		sequence = append(sequence, value)
	}
	return sequence, rows.Err()
}
