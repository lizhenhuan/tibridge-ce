// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// externalMatrixCase is one entry of an externally generated case list. The
// generator owns what to test; this runner only executes it, so adding cases
// never means writing a new Go test. Every SQL string may use {schema}, which
// the runner replaces with the unique schema it creates for the case.
type externalMatrixCase struct {
	CaseID         string   `json:"case_id"`
	Source         string   `json:"source"` // mysql | pg
	Target         string   `json:"target"` // tidb
	Table          string   `json:"table"`
	SourceDDL      string   `json:"source_ddl"`
	TargetDDL      string   `json:"target_ddl"`
	SetupSQL       []string `json:"setup_sql"`
	IncrementalSQL []string `json:"incremental_sql"`
	ProbeQuery     string   `json:"probe_query"`
	ProbeExpect    string   `json:"probe_expect"`
	Query          string   `json:"query"`
	Columns        int      `json:"columns"`
	ExpectedRows   int      `json:"expected_rows"`
}

type externalMatrixFile struct {
	Version int                  `json:"version"`
	Cases   []externalMatrixCase `json:"cases"`
}

const envExternalCases = "TIBRIDGE_E2E_CASES"

// TestExternalMatrixCases runs a generated case list on a long-lived lab. The
// containers start once; each case gets its own schema and is dropped after the
// row-by-row comparison, so thousands of cases do not pay the compose cost.
func TestExternalMatrixCases(t *testing.T) {
	path := os.Getenv(envExternalCases)
	if path == "" {
		t.Skip("set " + envExternalCases + " to a JSON case list to run the external matrix")
	}
	lab := RequireCompose(t)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read case list: %v", err)
	}
	var list externalMatrixFile
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("parse case list: %v", err)
	}
	if len(list.Cases) == 0 {
		t.Fatal("case list is empty")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
	defer cancel()

	services := []string{"mysql", "tidb"}
	for _, c := range list.Cases {
		if c.Source == "pg" {
			services = append(services, "pg")
			break
		}
	}
	project := &Compose{t: t, project: lab.project + "-ext", file: lab.file, password: lab.password,
		results: filepath.Join(lab.results, "external")}
	if err := os.MkdirAll(project.results, 0o700); err != nil {
		t.Fatalf("create results dir: %v", err)
	}
	if err := project.Up(ctx, nil, services...); err != nil {
		t.Fatalf("start lab: %v", err)
	}
	defer func() { _ = project.Down(context.Background()) }()

	mysqlPort, err := project.Port(ctx, "mysql", 3306)
	if err != nil {
		t.Fatalf("mysql port: %v", err)
	}
	tidbPort, err := project.Port(ctx, "tidb", 4000)
	if err != nil {
		t.Fatalf("tidb port: %v", err)
	}
	target, err := project.MySQLPortAs(ctx, tidbPort, "", "")
	if err != nil {
		t.Fatalf("connect tidb: %v", err)
	}
	defer target.Close()

	var passed, failed int
	for index := range list.Cases {
		c := list.Cases[index]
		t.Run(c.CaseID, func(t *testing.T) {
			if c.Source != "mysql" && c.Source != "pg" {
				t.Skipf("source %s is not wired into the external runner yet", c.Source)
			}
			if c.Target != "tidb" {
				t.Skipf("target %s is not wired into the external runner yet", c.Target)
			}
			started := time.Now()
			err := runExternalCase(ctx, project, target, c, mysqlPort, tidbPort)
			report := map[string]any{"case_id": c.CaseID, "duration_ms": time.Since(started).Milliseconds()}
			if err != nil {
				failed++
				report["result"] = "fail"
				report["error"] = err.Error()
				t.Errorf("%s: %v", c.CaseID, err)
			} else {
				passed++
				report["result"] = "pass"
			}
			raw, _ := json.MarshalIndent(report, "", "  ")
			_ = os.WriteFile(filepath.Join(project.results, safeName(c.CaseID)+".json"), raw, 0o600)
		})
	}
	t.Logf("external matrix: %d passed, %d failed", passed, failed)
}

func runExternalCase(ctx context.Context, lab *Compose, target *sql.DB, c externalMatrixCase,
	mysqlPort, tidbPort string) error {
	schema := "mx_" + randomHex(6)
	replace := func(s string) string { return strings.ReplaceAll(s, "{schema}", schema) }

	var source *sql.DB
	var sourcePort string
	var sourceDatabase string
	switch c.Source {
	case "mysql":
		var err error
		source, err = lab.MySQLPortAs(ctx, mysqlPort, "", lab.password)
		if err != nil {
			return fmt.Errorf("connect mysql source: %w", err)
		}
		sourcePort = mysqlPort
		if _, err := source.ExecContext(ctx, "CREATE DATABASE "+schema); err != nil {
			source.Close()
			return fmt.Errorf("create source database: %w", err)
		}
		defer func() { _, _ = source.ExecContext(context.Background(), "DROP DATABASE "+schema) }()
	case "pg":
		pgPort, err := lab.Port(ctx, "pg", 5432)
		if err != nil {
			return err
		}
		source, err = lab.PostgresPort(ctx, pgPort, labPostgresDatabase)
		if err != nil {
			return fmt.Errorf("connect pg source: %w", err)
		}
		sourcePort = pgPort
		sourceDatabase = labPostgresDatabase
		if _, err := source.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
			source.Close()
			return fmt.Errorf("create source schema: %w", err)
		}
		defer func() { _, _ = source.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	}
	defer source.Close()

	if _, err := target.ExecContext(ctx, "CREATE DATABASE "+schema); err != nil {
		return fmt.Errorf("create target database: %w", err)
	}
	defer func() { _, _ = target.ExecContext(context.Background(), "DROP DATABASE "+schema) }()

	if _, err := source.ExecContext(ctx, replace(c.SourceDDL)); err != nil {
		return fmt.Errorf("source ddl: %w", err)
	}
	if _, err := target.ExecContext(ctx, replace(c.TargetDDL)); err != nil {
		return fmt.Errorf("target ddl: %w", err)
	}
	for _, stmt := range c.SetupSQL {
		if _, err := source.ExecContext(ctx, replace(stmt)); err != nil {
			return fmt.Errorf("setup: %w", err)
		}
	}

	handle, err := startOrdinaryDialect(ctx, lab, DialectSpec{
		Source: c.Source, SourcePort: sourcePort, SourceDatabase: sourceDatabase,
		Target: c.Target, TargetPort: tidbPort, TargetPassword: "",
		SourceTable: schema + "." + c.Table, TargetTable: schema + "." + c.Table,
		Applier: safeName(c.CaseID),
	})
	if err != nil {
		return fmt.Errorf("start applier: %w", err)
	}
	defer handle.Stop()
	rows := c.ExpectedRows
	if rows <= 0 {
		rows = 1024
	}
	if err := waitRows(ctx, target, "SELECT COUNT(*) FROM "+schema+"."+c.Table, rows, 10*time.Minute); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	if len(c.IncrementalSQL) > 0 {
		for _, stmt := range c.IncrementalSQL {
			if _, err := source.ExecContext(ctx, replace(stmt)); err != nil {
				return fmt.Errorf("incremental: %w", err)
			}
		}
		if c.ProbeQuery != "" {
			if err := waitUntil(ctx, 5*time.Minute, func() error {
				var got string
				if err := target.QueryRowContext(ctx, replace(c.ProbeQuery)).Scan(&got); err != nil {
					return err
				}
				if got != c.ProbeExpect {
					return fmt.Errorf("probe = %s, want %s", got, c.ProbeExpect)
				}
				return nil
			}); err != nil {
				return fmt.Errorf("incremental did not converge: %w", err)
			}
		}
	}

	query := replace(c.Query)
	src, err := Snapshot(ctx, source, query, c.Columns)
	if err != nil {
		return fmt.Errorf("snapshot source: %w", err)
	}
	dst, err := Snapshot(ctx, target, query, c.Columns)
	if err != nil {
		return fmt.Errorf("snapshot target: %w", err)
	}
	if _, err := AssertConsistent(c.CaseID, src, dst); err != nil {
		return err
	}
	return nil
}

func safeName(id string) string {
	replacer := strings.NewReplacer("/", "_", "|", "_", ":", "_", " ", "_")
	return replacer.Replace(id)
}
