// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
	// SourceQuery, when set, is the source-dialect query used to snapshot the
	// source; Query stays valid on the TiDB target. It carries expressions such
	// as SQL Server CONVERT(varchar(23), col, 121) that cannot run on TiDB.
	SourceQuery  string `json:"source_query,omitempty"`
	Query        string `json:"query"`
	Columns      int    `json:"columns"`
	ExpectedRows int    `json:"expected_rows"`
	// KillAfterRows makes the runner SIGKILL the applier once the target holds
	// at least this many rows of the snapshot, then restart it from its
	// checkpoint. It emulates a crash during the initial snapshot.
	KillAfterRows int `json:"kill_after_rows,omitempty"`
	// DDLAfterSnapshot runs schema changes after the snapshot and before the
	// incremental statements. Each entry applies to the target first, then the
	// source, matching an operator who prepares the target before the source
	// changes.
	DDLAfterSnapshot []externalDDL `json:"ddl_after_snapshot,omitempty"`
	// DDLExpectStop asserts the capture stops on the schema drift instead of
	// silently diverging; the runner then compares the pre-DDL rows only.
	DDLExpectStop bool `json:"ddl_expect_stop,omitempty"`
	// PreDDLQuery selects the rows and columns that existed before the DDL; it
	// must filter out rows inserted after it.
	PreDDLQuery   string `json:"pre_ddl_query,omitempty"`
	PreDDLColumns int    `json:"pre_ddl_columns,omitempty"`
}

// externalDDL is one schema change of the DDL variants.
type externalDDL struct {
	Target string `json:"target,omitempty"`
	Source string `json:"source,omitempty"`
}

type externalMatrixFile struct {
	Version int                  `json:"version"`
	Cases   []externalMatrixCase `json:"cases"`
}

const envExternalCases = "TIBRIDGE_E2E_CASES"

// mssqlCorpusDatabase keeps every SQL Server case in one database: a database
// per case would spawn a capture job per case, while a schema per case already
// isolates the tables and capture instances.
const mssqlCorpusDatabase = "corpus_e2e"

// externalLabPorts are the loopback ports the external runner needs.
type externalLabPorts struct {
	mysql  string
	tidb   string
	mssql  string
	oracle string
}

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
	profiles := []string{"tidb"}
	var needPG, needMSSQL, needOracle bool
	for _, c := range list.Cases {
		switch c.Source {
		case "pg":
			needPG = true
		case "mssql":
			needMSSQL = true
		case "oracle":
			needOracle = true
		}
	}
	if needPG {
		services = append(services, "pg")
	}
	if needMSSQL {
		services = append(services, "mssql")
		profiles = append(profiles, "mssql")
	}
	if needOracle {
		services = append(services, "oracle")
		profiles = append(profiles, "oracle")
	}
	project := &Compose{t: t, project: lab.project + "-ext", file: lab.file, password: lab.password,
		results: filepath.Join(lab.results, "external")}
	if err := os.MkdirAll(project.results, 0o700); err != nil {
		t.Fatalf("create results dir: %v", err)
	}
	if err := project.Up(ctx, profiles, services...); err != nil {
		t.Fatalf("start lab: %v", err)
	}
	defer func() { _ = project.Down(context.Background()) }()

	ports := externalLabPorts{}
	if ports.mysql, err = project.Port(ctx, "mysql", 3306); err != nil {
		t.Fatalf("mysql port: %v", err)
	}
	if ports.tidb, err = project.Port(ctx, "tidb", 4000); err != nil {
		t.Fatalf("tidb port: %v", err)
	}
	if needMSSQL {
		if ports.mssql, err = project.Port(ctx, "mssql", 1433); err != nil {
			t.Fatalf("mssql port: %v", err)
		}
		admin, err := project.MSSQLPort(ctx, ports.mssql, "master")
		if err != nil {
			t.Fatalf("connect mssql master: %v", err)
		}
		// IF DB_ID guards a lab that survives a failed run, as the compose
		// project stays up between reruns.
		if _, err := admin.ExecContext(ctx, "IF DB_ID(N'"+mssqlCorpusDatabase+"') IS NULL CREATE DATABASE "+mssqlCorpusDatabase); err != nil {
			admin.Close()
			t.Fatalf("create mssql database: %v", err)
		}
		admin.Close()
	}
	var ora *oracleLab
	if needOracle {
		if ports.oracle, err = project.Port(ctx, "oracle", 1521); err != nil {
			t.Fatalf("oracle port: %v", err)
		}
		if ora, err = prepareOracleLab(ctx, project, ports.oracle, project.results); err != nil {
			t.Fatalf("prepare oracle lab: %v", err)
		}
	}
	target, err := project.MySQLPortAs(ctx, ports.tidb, "", "")
	if err != nil {
		t.Fatalf("connect tidb: %v", err)
	}
	defer target.Close()

	var passed, failed, skipped int
	type caseResult struct {
		CaseID     string `json:"case_id"`
		Source     string `json:"source"`
		Target     string `json:"target"`
		Table      string `json:"table"`
		Result     string `json:"result"`
		DurationMS int64  `json:"duration_ms"`
		Error      string `json:"error,omitempty"`
	}
	results := make([]caseResult, 0, len(list.Cases))
	for index := range list.Cases {
		c := list.Cases[index]
		t.Run(c.CaseID, func(t *testing.T) {
			if c.Source != "mysql" && c.Source != "pg" && c.Source != "mssql" && c.Source != "oracle" {
				skipped++
				t.Skipf("source %s is not wired into the external runner yet", c.Source)
			}
			if c.Target != "tidb" {
				skipped++
				t.Skipf("target %s is not wired into the external runner yet", c.Target)
			}
			started := time.Now()
			err := runExternalCase(ctx, project, target, c, ports, ora)
			entry := caseResult{CaseID: c.CaseID, Source: c.Source, Target: c.Target, Table: c.Table,
				DurationMS: time.Since(started).Milliseconds()}
			report := map[string]any{
				"case_id":         c.CaseID,
				"source":          c.Source,
				"target":          c.Target,
				"table":           c.Table,
				"expected_rows":   c.ExpectedRows,
				"kill_after_rows": c.KillAfterRows,
				"duration_ms":     entry.DurationMS,
			}
			if err != nil {
				failed++
				entry.Result = "fail"
				entry.Error = err.Error()
				report["result"] = "fail"
				report["error"] = err.Error()
				t.Errorf("%s: %v", c.CaseID, err)
			} else {
				passed++
				entry.Result = "pass"
				report["result"] = "pass"
			}
			results = append(results, entry)
			raw, _ := json.MarshalIndent(report, "", "  ")
			_ = os.WriteFile(filepath.Join(project.results, safeName(c.CaseID)+".json"), raw, 0o600)
		})
	}
	t.Logf("external matrix: %d passed, %d failed, %d skipped", passed, failed, skipped)
	// One aggregate file lets a 10k batch be triaged without reading 10k
	// result.json files; csv is what a spreadsheet or review queue consumes.
	summary, _ := json.MarshalIndent(map[string]any{
		"total": len(results), "passed": passed, "failed": failed, "skipped": skipped,
		"cases": results,
	}, "", "  ")
	_ = os.WriteFile(filepath.Join(project.results, "summary.json"), summary, 0o600)
	if file, err := os.Create(filepath.Join(project.results, "summary.csv")); err == nil {
		writer := csv.NewWriter(file)
		_ = writer.Write([]string{"case_id", "source", "target", "table", "result", "duration_ms", "error"})
		for _, entry := range results {
			_ = writer.Write([]string{entry.CaseID, entry.Source, entry.Target, entry.Table,
				entry.Result, strconv.FormatInt(entry.DurationMS, 10), entry.Error})
		}
		writer.Flush()
		_ = file.Close()
	}
}

func runExternalCase(ctx context.Context, lab *Compose, target *sql.DB, c externalMatrixCase,
	ports externalLabPorts, ora *oracleLab) error {
	schema := "mx_" + randomHex(6)
	applier := safeName(c.CaseID)
	sourceSchema := schema
	replace := func(s string) string { return strings.ReplaceAll(s, "{schema}", schema) }
	sourceReplace := replace

	var source *sql.DB
	var sourceExec func(context.Context, string) error
	var cleanup func()
	var sourcePort string
	var sourceDatabase string
	var oracleOwner string
	var oracleTableName string
	switch c.Source {
	case "mysql":
		var err error
		source, err = lab.MySQLPortAs(ctx, ports.mysql, "", lab.password)
		if err != nil {
			return fmt.Errorf("connect mysql source: %w", err)
		}
		sourceExec = func(ctx context.Context, stmt string) error {
			_, err := source.ExecContext(ctx, stmt)
			return err
		}
		sourcePort = ports.mysql
		if _, err := source.ExecContext(ctx, "CREATE DATABASE "+schema); err != nil {
			source.Close()
			return fmt.Errorf("create source database: %w", err)
		}
		cleanup = func() {
			_, _ = source.ExecContext(context.Background(), "DROP DATABASE "+schema)
		}
	case "pg":
		pgPort, err := lab.Port(ctx, "pg", 5432)
		if err != nil {
			return err
		}
		source, err = lab.PostgresPort(ctx, pgPort, labPostgresDatabase)
		if err != nil {
			return fmt.Errorf("connect pg source: %w", err)
		}
		sourceExec = func(ctx context.Context, stmt string) error {
			_, err := source.ExecContext(ctx, stmt)
			return err
		}
		sourcePort = pgPort
		sourceDatabase = labPostgresDatabase
		if _, err := source.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
			source.Close()
			return fmt.Errorf("create source schema: %w", err)
		}
		// A logical slot outlives a killed applier; drop it in cleanup, which
		// runs after handle.Stop() and before the pool closes. A separate
		// defer registered here would run last, after source.Close.
		cleanup = func() {
			dropPGSlot(source, pgSlotName(applier))
			_, _ = source.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		}
	case "mssql":
		var err error
		source, err = lab.MSSQLPort(ctx, ports.mssql, mssqlCorpusDatabase)
		if err != nil {
			return fmt.Errorf("connect mssql source: %w", err)
		}
		sourceExec = func(ctx context.Context, stmt string) error {
			_, err := source.ExecContext(ctx, stmt)
			return err
		}
		sourcePort = ports.mssql
		sourceDatabase = mssqlCorpusDatabase
		if _, err := source.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
			source.Close()
			return fmt.Errorf("create source schema: %w", err)
		}
		cleanup = func() { dropMSSQLCase(source, schema, c.Table) }
	case "oracle":
		if ora == nil {
			return fmt.Errorf("oracle source needs a prepared oracle lab")
		}
		sourcePort = ora.port
		oracleOwner = oracleCaseOwner(schema)
		sourceSchema = oracleOwner
		sourceReplace = func(s string) string { return strings.ReplaceAll(s, "{schema}", oracleOwner) }
		_, oracleTableName, _ = oracleTableRefs(sourceReplace(c.SourceDDL))
		if err := oracleCreateOwner(ctx, lab, oracleOwner); err != nil {
			return fmt.Errorf("create oracle owner: %w", err)
		}
		sourceExec = func(ctx context.Context, stmt string) error {
			_, err := oracleRunSQL(ctx, lab, true, stmt)
			return err
		}
		cleanup = func() { oracleDropOwner(lab, oracleOwner) }
	}
	defer func() {
		if cleanup != nil {
			cleanup()
		}
		if source != nil {
			source.Close()
		}
	}()

	if _, err := target.ExecContext(ctx, "CREATE DATABASE "+schema); err != nil {
		return fmt.Errorf("create target database: %w", err)
	}
	defer func() { _, _ = target.ExecContext(context.Background(), "DROP DATABASE "+schema) }()

	sourceDDL := sourceReplace(c.SourceDDL)
	if err := sourceExec(ctx, sourceDDL); err != nil {
		return fmt.Errorf("source ddl: %w", err)
	}
	if c.Source == "oracle" {
		// LogMiner emits a full row image only with full-column supplemental
		// logging on the table, as the Oracle route test does.
		if err := oracleSupplemental(ctx, lab, sourceDDL); err != nil {
			return fmt.Errorf("supplemental logging: %w", err)
		}
	}
	if _, err := target.ExecContext(ctx, replace(c.TargetDDL)); err != nil {
		return fmt.Errorf("target ddl: %w", err)
	}
	for _, stmt := range c.SetupSQL {
		if err := sourceExec(ctx, sourceReplace(stmt)); err != nil {
			return fmt.Errorf("setup: %w", err)
		}
	}

	sourceTable := sourceSchema + "." + c.Table
	if c.Source == "oracle" {
		sourceTable = oraclePDB + "." + oracleOwner + "." + oracleTableName
	}
	spec := DialectSpec{
		Source: c.Source, SourcePort: sourcePort, SourceDatabase: sourceDatabase,
		Target: c.Target, TargetPort: ports.tidb, TargetPassword: "",
		SourceTable: sourceTable, TargetTable: schema + "." + c.Table,
		Applier: applier,
	}
	if c.Source == "oracle" {
		spec.SourceUser = ora.captureUser
		spec.SourcePasswordFile = ora.passwordFile
	}
	handle, err := startOrdinaryDialect(ctx, lab, spec)
	if err != nil {
		return fmt.Errorf("start applier: %w", err)
	}
	// Capture the variable, not the first handle: the crash path replaces it.
	defer func() { handle.Stop() }()
	if c.KillAfterRows > 0 {
		// Kill as soon as enough snapshot rows landed, then resume from the
		// checkpoint; the final row-by-row comparison proves the restart
		// neither lost nor duplicated a row.
		if err := waitAtLeastOrExit(ctx, target, countQuery(schema, c.Table), c.KillAfterRows, snapshotWait(), handle); err != nil {
			return fmt.Errorf("crash point: %w", err)
		}
		handle.Stop()
		if handle, err = startOrdinaryDialect(ctx, lab, spec); err != nil {
			return fmt.Errorf("restart applier: %w", err)
		}
	}
	// expected_rows is the snapshot row count; a negative value keeps the
	// legacy default because the contract may omit the field.
	rows := c.ExpectedRows
	if rows < 0 {
		rows = 1024
	}
	if rows > 0 {
		if err := waitRowsOrExit(ctx, target, countQuery(schema, c.Table), rows, snapshotWait(), handle); err != nil {
			return fmt.Errorf("snapshot: %w", err)
		}
	}
	var preDDLSource, preDDLTarget Table
	if len(c.DDLAfterSnapshot) > 0 {
		if c.DDLExpectStop {
			if c.Source == "oracle" {
				return fmt.Errorf("ddl_expect_stop is not wired for oracle until the corpus exports it")
			}
			if c.PreDDLQuery == "" || c.PreDDLColumns <= 0 {
				return fmt.Errorf("ddl_expect_stop needs pre_ddl_query and pre_ddl_columns")
			}
			var err error
			if preDDLSource, err = Snapshot(ctx, source, sourceReplace(c.PreDDLQuery), c.PreDDLColumns); err != nil {
				return fmt.Errorf("pre-ddl snapshot source: %w", err)
			}
			if preDDLTarget, err = Snapshot(ctx, target, replace(targetQueryFor(c.Source, c.PreDDLQuery)), c.PreDDLColumns); err != nil {
				return fmt.Errorf("pre-ddl snapshot target: %w", err)
			}
		}
		for _, ddl := range c.DDLAfterSnapshot {
			if ddl.Target != "" {
				if _, err := target.ExecContext(ctx, replace(ddl.Target)); err != nil {
					return fmt.Errorf("target ddl: %w", err)
				}
			}
			if ddl.Source != "" {
				if err := sourceExec(ctx, sourceReplace(ddl.Source)); err != nil {
					return fmt.Errorf("source ddl: %w", err)
				}
			}
		}
	}
	if len(c.IncrementalSQL) > 0 {
		for _, stmt := range c.IncrementalSQL {
			if err := sourceExec(ctx, sourceReplace(stmt)); err != nil {
				return fmt.Errorf("incremental: %w", err)
			}
		}
		if c.ProbeQuery != "" && !c.DDLExpectStop {
			probe := replace(targetQueryFor(c.Source, c.ProbeQuery))
			if err := waitUntilOrExit(ctx, probeWait(), 2*time.Second, handle, func() error {
				var got string
				if err := target.QueryRowContext(ctx, probe).Scan(&got); err != nil {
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
	if c.DDLExpectStop {
		exitCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		handle.WaitExit(exitCtx)
		stopped := exitCtx.Err() == nil
		cancel()
		if !stopped {
			return fmt.Errorf("capture kept running after ddl, want it to stop on schema drift")
		}
		if _, err := AssertConsistent(c.CaseID+"-pre-ddl", preDDLSource, preDDLTarget); err != nil {
			return err
		}
		return nil
	}

	if c.Source == "oracle" {
		// No Go Oracle client: compare source and target through the engine.
		// Retry until the incremental changes are visible, a count probe alone
		// can pass before the changed rows land.
		if err := waitUntilOrExit(ctx, probeWait(), 2*time.Second, handle, func() error {
			return oracleCompare(ctx, lab, spec, ports.tidb)
		}); err != nil {
			return fmt.Errorf("oracle compare did not converge: %w", err)
		}
		return nil
	}

	sourceQuery := c.Query
	if c.SourceQuery != "" {
		sourceQuery = c.SourceQuery
	}
	// Re-read both sides until they agree: an update/delete probe that only
	// counts rows is true before the change reaches TiDB, and comparing once
	// would race the applier.
	if err := waitUntilOrExit(ctx, probeWait(), time.Second, handle, func() error {
		src, err := Snapshot(ctx, source, sourceReplace(sourceQuery), c.Columns)
		if err != nil {
			return fmt.Errorf("snapshot source: %w", err)
		}
		dst, err := Snapshot(ctx, target, replace(targetQueryFor(c.Source, c.Query)), c.Columns)
		if err != nil {
			return fmt.Errorf("snapshot target: %w", err)
		}
		_, err = AssertConsistent(c.CaseID, src, dst)
		return err
	}); err != nil {
		return fmt.Errorf("rows did not converge: %w", err)
	}
	return nil
}

// targetQueryFor rewrites the source's identifier quoting into the MySQL/TiDB
// dialect the target uses. The corpus emits each case's query in the source
// dialect, but the target is always TiDB here.
func targetQueryFor(source, query string) string {
	switch source {
	case "mssql":
		// SQL Server quotes identifiers with [name]; TiDB uses backticks.
		return strings.NewReplacer("[", "`", "]", "`").Replace(query)
	case "pg", "oracle":
		// Both quote identifiers with "name" (string literals use single
		// quotes in the corpus); the TiDB target needs backticks.
		return strings.ReplaceAll(query, `"`, "`")
	default:
		return query
	}
}

// snapshotWait and probeWait keep a failing case cheap: an incremental
// change lands in seconds, but a literal probe that can never match used to
// burn five minutes per case. Operators can raise them for slow labs.
func snapshotWait() time.Duration { return envDuration("TIBRIDGE_E2E_SNAPSHOT_TIMEOUT", 5*time.Minute) }
func probeWait() time.Duration    { return envDuration("TIBRIDGE_E2E_PROBE_TIMEOUT", 90*time.Second) }

func envDuration(name string, fallback time.Duration) time.Duration {
	if raw := os.Getenv(name); raw != "" {
		if value, err := time.ParseDuration(raw); err == nil && value > 0 {
			return value
		}
	}
	return fallback
}

// pgSlotName is the default slot the applier uses: ticdc_ plus the lower-case
// applier name, 63 bytes at most.
func pgSlotName(applier string) string {
	var b strings.Builder
	b.WriteString("ticdc_")
	for _, r := range strings.ToLower(applier) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	name := b.String()
	if len(name) > 63 {
		name = name[:63]
	}
	return name
}

// dropPGSlot releases the slot after the applier stopped, terminating a
// lingering walsender first. A slot that was never created is a no-op.
func dropPGSlot(db *sql.DB, slot string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for attempt := 0; attempt < 5; attempt++ {
		var active sql.NullInt64
		if err := db.QueryRowContext(ctx,
			"SELECT active_pid FROM pg_replication_slots WHERE slot_name = $1", slot).Scan(&active); err != nil {
			return
		}
		if active.Valid {
			_, _ = db.ExecContext(ctx, "SELECT pg_terminate_backend($1)", active.Int64)
		}
		result, err := db.ExecContext(ctx,
			"SELECT pg_drop_replication_slot($1) FROM pg_replication_slots WHERE slot_name = $1 AND active = false", slot)
		if err == nil {
			if affected, _ := result.RowsAffected(); affected == 0 {
				return
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func countQuery(schema, table string) string {
	return "SELECT COUNT(*) FROM `" + schema + "`.`" + table + "`"
}

// waitAtLeastOrExit waits until the query returns at least want, but fails as
// soon as the applier exits: a dead capture never reaches the count, and a 10
// minute poll would make every broken case look like a hang.
func waitAtLeastOrExit(ctx context.Context, db *sql.DB, query string, want int, timeout time.Duration, handle *SyncHandle) error {
	var last int
	return waitUntilOrExit(ctx, timeout, 500*time.Millisecond, handle, func() error {
		if err := db.QueryRowContext(ctx, query).Scan(&last); err != nil {
			return err
		}
		if last >= want {
			return nil
		}
		return fmt.Errorf("waiting for at least %d rows, last saw %d", want, last)
	})
}

// waitRowsOrExit is waitRows with the same early-exit check.
func waitRowsOrExit(ctx context.Context, db *sql.DB, query string, want int, timeout time.Duration, handle *SyncHandle) error {
	var last int
	return waitUntilOrExit(ctx, timeout, 500*time.Millisecond, handle, func() error {
		if err := db.QueryRowContext(ctx, query).Scan(&last); err != nil {
			return err
		}
		if last == want {
			return nil
		}
		return fmt.Errorf("waiting for %d rows, last saw %d", want, last)
	})
}

// waitUntilOrExit is waitUntilEvery that stops at an applier exit instead of
// retrying a count that can never arrive.
func waitUntilOrExit(ctx context.Context, timeout, interval time.Duration, handle *SyncHandle, probe func() error) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if handle != nil && handle.Exited() {
			return fmt.Errorf("applier exited while waiting: %v", handle.ExitError())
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

// dropMSSQLCase removes the capture instance before the table, then the empty
// schema, so a rerun starts without CDC metadata or a leftover table.
func dropMSSQLCase(db *sql.DB, schema, table string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, _ = db.ExecContext(ctx, `IF EXISTS (SELECT 1 FROM cdc.change_tables WHERE source_schema = @p1 AND source_name = @p2)
    EXEC sys.sp_cdc_disable_table @source_schema = @p1, @source_name = @p2, @capture_instance = N'all';
IF OBJECT_ID(@p1 + N'.' + @p2, N'U') IS NOT NULL
    EXEC(N'DROP TABLE ' + QUOTENAME(@p1) + N'.' + QUOTENAME(@p2));
IF EXISTS (SELECT 1 FROM sys.schemas WHERE name = @p1)
    EXEC(N'DROP SCHEMA ' + QUOTENAME(@p1));`, schema, table)
}

func safeName(id string) string {
	replacer := strings.NewReplacer("/", "_", "|", "_", ":", "_", " ", "_")
	return replacer.Replace(id)
}
