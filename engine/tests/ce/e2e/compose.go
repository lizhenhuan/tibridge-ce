// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Compose drives one isolated `docker compose` project. Every smoke scenario
// creates its own project so a failed run never leaks into the next one, and
// the compose file only binds 127.0.0.1.
type Compose struct {
	t        *testing.T
	project  string
	file     string
	password string
	results  string
}

// ComposeFile names the lab definition. Ordinary-table and TiDB-source routes
// share the same file; profiles select the services.
const composeOrdinaryTables = "../ordinary-tables/compose.yaml"

// labPostgresDatabase is the database the lab PostgreSQL service creates. It
// must match POSTGRES_DB in compose.yaml; keeping it in one place stops the
// two from drifting apart.
const labPostgresDatabase = "ce"

// RequireCompose skips unless the lab is configured and returns the project.
func RequireCompose(t *testing.T) *Compose {
	t.Helper()
	if os.Getenv(envLab) != "1" {
		t.Skip("set " + envLab + "=1 to run smoke scenarios against a compose lab")
	}
	password := os.Getenv(envPassword)
	if password == "" {
		t.Fatalf("%s must hold the lab password", envPassword)
	}
	project := os.Getenv(envProject)
	if project == "" {
		t.Fatalf("%s must name an isolated compose project", envProject)
	}
	results := os.Getenv(envResults)
	if results == "" {
		results = t.TempDir()
	}
	if err := os.MkdirAll(results, 0o700); err != nil {
		t.Fatalf("create results dir: %v", err)
	}
	file, err := filepath.Abs(composeOrdinaryTables)
	if err != nil {
		t.Fatalf("resolve compose file: %v", err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("compose file %s: %v", file, err)
	}
	return &Compose{t: t, project: project, file: file, password: password, results: results}
}

// Run executes a compose subcommand. The lab password is redacted from every
// diagnostic so a failed assertion never prints a secret into CI logs.
func (c *Compose) Run(ctx context.Context, args ...string) (string, error) {
	c.t.Helper()
	command := append([]string{"compose", "-p", c.project, "-f", c.file}, args...)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", command...)
	cmd.Env = append(os.Environ(), envPassword+"="+c.password)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, c.redact(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// RunStdin runs a compose subcommand with stdin attached, for tools such as
// sqlplus that read their script from standard input. The caller passes the
// timeout because instance preparation (shutdown/startup mount) can outlast a
// plain query.
func (c *Compose) RunStdin(ctx context.Context, timeout time.Duration, input string, args ...string) (string, error) {
	c.t.Helper()
	command := append([]string{"compose", "-p", c.project, "-f", c.file}, args...)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", command...)
	cmd.Env = append(os.Environ(), envPassword+"="+c.password)
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// sqlplus prints ORA- errors on stdout, not stderr, so a failure without
		// stdout hides the actual cause.
		return "", fmt.Errorf("docker %s: %w: stdout=%s stderr=%s", strings.Join(args, " "), err,
			c.redact(stdout.String()), c.redact(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (c *Compose) redact(message string) string {
	if c.password == "" {
		return message
	}
	return strings.ReplaceAll(message, c.password, "[redacted]")
}

// Up starts the named services with the given profiles, then waits for each
// one to answer a protocol-level probe. It deliberately does not use
// `docker compose --wait`: podman-compose has no --wait, and --wait only
// confirms a container is running, not that the database accepts queries.
func (c *Compose) Up(ctx context.Context, profiles []string, services ...string) error {
	args := []string{"up", "-d"}
	for _, profile := range profiles {
		args = append(args, "--profile", profile)
	}
	args = append(args, services...)
	if _, err := c.Run(ctx, args...); err != nil {
		return err
	}
	// Wait for the MySQL-compatible client proxy first when present, because
	// the TiDB probe reaches TiDB through the mysql service.
	ordered := make([]string, 0, len(services))
	for _, svc := range services {
		if svc == "mysql" {
			ordered = append(ordered, svc)
		}
	}
	for _, svc := range services {
		if svc != "mysql" {
			ordered = append(ordered, svc)
		}
	}
	for _, svc := range ordered {
		if err := c.waitReady(ctx, svc); err != nil {
			return err
		}
	}
	return nil
}

// waitReady blocks until one compose service answers a protocol-level probe.
func (c *Compose) waitReady(ctx context.Context, service string) error {
	timeout := 5 * time.Minute
	switch service {
	case "oracle", "mssql":
		// First start initialises the instance; allow more time.
		timeout = 10 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.probeReady(ctx, service); err == nil {
			return nil
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("service %s not ready after %s: %v", service, timeout, last)
}

// probeReady runs one protocol-level readiness check for a lab service.
func (c *Compose) probeReady(ctx context.Context, service string) error {
	switch service {
	case "mysql":
		_, err := c.Run(ctx, "exec", "-T", "mysql", "sh", "-c",
			`MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysqladmin -h127.0.0.1 -P3306 -uroot ping --silent`)
		return err
	case "pg":
		_, err := c.Run(ctx, "exec", "-T", "pg", "pg_isready", "-h", "127.0.0.1", "-p", "5432", "-U", "postgres")
		return err
	case "mssql":
		_, err := c.Run(ctx, "exec", "-T", "mssql", "sh", "-c",
			`SQLCMDPASSWORD="$MSSQL_SA_PASSWORD" /opt/mssql-tools18/bin/sqlcmd -S localhost -U sa -C -b -Q "SELECT 1"`)
		return err
	case "oracle":
		_, err := c.Run(ctx, "exec", "-T", "oracle", "healthcheck.sh")
		return err
	case "tidb":
		// TiDB speaks the MySQL protocol; use the mysql client container.
		if err := c.probeReady(ctx, "mysql"); err != nil {
			return err
		}
		_, err := c.Run(ctx, "exec", "-T", "mysql", "mysql", "-htidb", "-P4000", "-uroot", "-NB", "-e", "SELECT 1")
		return err
	default:
		return fmt.Errorf("no readiness probe for service %q", service)
	}
}

// Down removes the project, including every profile it ever started.
func (c *Compose) Down(ctx context.Context) error {
	_, err := c.Run(ctx, "--profile", "*", "down", "-v")
	return err
}

// Port returns the loopback port a service published for a container port.
func (c *Compose) Port(ctx context.Context, service string, containerPort int) (string, error) {
	c.t.Helper()
	out, err := c.Run(ctx, "port", service, strconv.Itoa(containerPort))
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 1 {
		return "", fmt.Errorf("service %s published %d addresses for port %d, want exactly one", service, len(lines), containerPort)
	}
	host, port, err := net.SplitHostPort(strings.TrimSpace(lines[0]))
	if err != nil {
		return "", fmt.Errorf("parse %q: %w", lines[0], err)
	}
	switch host {
	case "127.0.0.1", "::1", "localhost", "0.0.0.0":
		return port, nil
	default:
		return "", fmt.Errorf("service %s is published on %q, want loopback only", service, host)
	}
}

// WaitTCP blocks until a loopback port accepts connections or the context ends.
// It replaces the Python scripts' `until ... sleep 2` readiness loops.
func WaitTCP(ctx context.Context, address string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", address, 2*time.Second)
		if err == nil {
			conn.Close()
			return nil
		}
		last = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return fmt.Errorf("timed out waiting for %s: %w", address, last)
}

// syncOrdinaryTable is the Compose-flavoured counterpart of Lab.SyncOrdinaryTable:
// both binaries take the same flags, only the lab type differs.
func syncOrdinaryTable(ctx context.Context, lab *Compose, spec OrdinaryTableSpec) (RunReport, error) {
	lab.t.Helper()
	sourcePort, err := lab.Port(ctx, "mysql", 3306)
	if err != nil {
		return RunReport{}, err
	}
	passwordFile := filepath.Join(lab.results, "password")
	if err := os.WriteFile(passwordFile, []byte(lab.password), 0o600); err != nil {
		return RunReport{}, err
	}
	mapping := filepath.Join(lab.results, "mapping-"+spec.Applier+".json")
	body, err := json.Marshal(map[string]any{
		"tables": []map[string]string{{
			"source":        spec.SourceTable,
			"target_schema": trimSchema(spec.TargetTable),
			"target_table":  trimTable(spec.TargetTable),
		}},
	})
	if err != nil {
		return RunReport{}, err
	}
	if err := os.WriteFile(mapping, body, 0o600); err != nil {
		return RunReport{}, err
	}
	binary := os.Getenv(envBinary)
	if binary == "" {
		return RunReport{}, fmt.Errorf("%s must point at the cdc-source binary", envBinary)
	}
	logPath := filepath.Join(lab.results, "sync-"+spec.Applier+".log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return RunReport{}, err
	}
	defer logFile.Close()
	sinkURI := fmt.Sprintf("mysql://root:%s@127.0.0.1:%s/?time-zone=UTC", lab.password, sourcePort)
	command := exec.CommandContext(ctx, binary, "mysql", "sync",
		"--mysql-address", "127.0.0.1:"+sourcePort,
		"--mysql-user", "root",
		"--mysql-password-file", passwordFile,
		"--mysql-consistent-snapshot",
		"--mapping", mapping,
		"--applier-name", spec.Applier,
		"--source-id", "mysql:"+spec.Applier,
		"--checkpoint-schema", trimSchema(spec.TargetTable),
		"--checkpoint-interval", "500ms",
	)
	command.Env = append(os.Environ(), "MYSQL_APPLIER_SINK_URI="+sinkURI)
	command.Stdout = logFile
	command.Stderr = logFile
	report := RunReport{Log: logPath, Checks: []string{"ordinary-table snapshot"}}
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if asExitError(err, &exit) {
			report.ExitCode = exit.ExitCode()
		}
		return report, fmt.Errorf("cdc-source mysql sync exited: %w (log %s)", err, logPath)
	}
	return report, nil
}

// MySQLPort opens a MySQL-protocol client on an explicit loopback port. TiDB
// speaks the MySQL protocol, so the TiDB-source route reuses it.
func (c *Compose) MySQLPort(ctx context.Context, port, database string) (*sql.DB, error) {
	return c.MySQLPortAs(ctx, port, database, c.password)
}

// MySQLPortAs is MySQLPort with an explicit password. TiDB's lab root account
// has no password, MySQL's does; the password therefore follows the target.
func (c *Compose) MySQLPortAs(ctx context.Context, port, database, password string) (*sql.DB, error) {
	c.t.Helper()
	dsn := fmt.Sprintf("root:%s@tcp(127.0.0.1:%s)/%s?parseTime=false&multiStatements=true", password, port, database)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	pingCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping 127.0.0.1:%s: %w", port, err)
	}
	return db, nil
}

// DialectSpec describes one ordinary-table sync with a real target endpoint.
type DialectSpec struct {
	Source         string
	SourcePort     string
	SourceDatabase string
	// SourceUser and SourcePasswordFile override the source login for engines
	// whose capture account is not the lab superuser (Oracle).
	SourceUser         string
	SourcePasswordFile string
	Target             string
	TargetPort         string
	TargetPassword     string
	SourceTable        string
	TargetTable        string
	Applier            string
}

// syncOrdinaryDialect runs `cdc-source <source> sync` into the resolved target
// MySQL opens a MySQL-protocol client to the lab's mysql service on its
// resolved loopback port.
func (c *Compose) MySQL(ctx context.Context, database string) (*sql.DB, error) {
	c.t.Helper()
	port, err := c.Port(ctx, "mysql", 3306)
	if err != nil {
		return nil, err
	}
	return c.MySQLPort(ctx, port, database)
}

// WriteReport records the machine-readable result of a scenario next to the
// captured logs, mirroring result.json from the Python smoke scripts.
func (c *Compose) WriteReport(name string, report any) error {
	path := filepath.Join(c.results, name+".json")
	body, err := jsonMarshal(report)
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o600)
}

// syncTiDBSource runs `cdc-source tidb sync` from a TiDB source into the lab
// MySQL sink. It mirrors syncOrdinaryTable but uses the TiDB endpoint flags.
func syncTiDBSource(ctx context.Context, lab *Compose, schema, applier string) (RunReport, error) {
	lab.t.Helper()
	tidbPort, err := lab.Port(ctx, "tidb", 4000)
	if err != nil {
		return RunReport{}, err
	}
	mysqlPort, err := lab.Port(ctx, "mysql", 3306)
	if err != nil {
		return RunReport{}, err
	}
	passwordFile := filepath.Join(lab.results, "password")
	if err := os.WriteFile(passwordFile, []byte(lab.password), 0o600); err != nil {
		return RunReport{}, err
	}
	mapping := filepath.Join(lab.results, "mapping-"+applier+".json")
	body, err := json.Marshal(map[string]any{
		"tables": []map[string]string{{
			"source":        schema + ".orders",
			"target_schema": schema,
			"target_table":  "orders",
		}},
	})
	if err != nil {
		return RunReport{}, err
	}
	if err := os.WriteFile(mapping, body, 0o600); err != nil {
		return RunReport{}, err
	}
	binary := os.Getenv(envBinary)
	if binary == "" {
		return RunReport{}, fmt.Errorf("%s must point at the cdc-source binary", envBinary)
	}
	logPath := filepath.Join(lab.results, "sync-"+applier+".log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return RunReport{}, err
	}
	defer logFile.Close()
	sinkURI := fmt.Sprintf("mysql://root:%s@127.0.0.1:%s/?time-zone=UTC", lab.password, mysqlPort)
	command := exec.CommandContext(ctx, binary, "tidb", "sync",
		"--tidb-address", "127.0.0.1:"+tidbPort,
		"--tidb-user", "root",
		"--tidb-password-file", passwordFile,
		"--tidb-consistent-snapshot",
		"--mapping", mapping,
		"--applier-name", applier,
		"--source-id", "tidb:"+applier,
		"--checkpoint-schema", schema,
		"--checkpoint-interval", "500ms",
	)
	command.Env = append(os.Environ(), "TIDB_APPLIER_SINK_URI="+sinkURI)
	command.Stdout = logFile
	command.Stderr = logFile
	report := RunReport{Log: logPath, Checks: []string{"tidb source snapshot"}}
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if asExitError(err, &exit) {
			report.ExitCode = exit.ExitCode()
		}
		return report, fmt.Errorf("cdc-source tidb sync exited: %w (log %s)", err, logPath)
	}
	return report, nil
}

// PostgresPort opens a PostgreSQL client on an explicit loopback port.
func (c *Compose) PostgresPort(ctx context.Context, port, database string) (*sql.DB, error) {
	c.t.Helper()
	dsn := fmt.Sprintf("host=127.0.0.1 port=%s user=postgres password=%s dbname=%s sslmode=disable", port, c.password, database)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	pingCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping 127.0.0.1:%s: %w", port, err)
	}
	return db, nil
}

// applierProcess is a running cdc-source capture that a scenario can kill and
// inspect. It replaces the Python scripts' Popen + poll()/pid bookkeeping.
type applierProcess struct {
	command *exec.Cmd
	logPath string
}

// startPostgresApplier launches `cdc-source postgres sync` against the proxy
// address and returns the handle. The caller owns stopping it.
func startPostgresApplier(ctx context.Context, lab *Compose, address, schema, applier string) (*applierProcess, error) {
	lab.t.Helper()
	passwordFile := filepath.Join(lab.results, "password")
	if err := os.WriteFile(passwordFile, []byte(lab.password), 0o600); err != nil {
		return nil, err
	}
	mapping := filepath.Join(lab.results, "mapping-"+applier+".json")
	body, err := json.Marshal(map[string]any{
		"tables": []map[string]string{{
			"source":        "ce.public." + schema + ".orders",
			"target_schema": schema,
			"target_table":  "orders",
		}},
	})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(mapping, body, 0o600); err != nil {
		return nil, err
	}
	binary := os.Getenv(envBinary)
	if binary == "" {
		return nil, fmt.Errorf("%s must point at the cdc-source binary", envBinary)
	}
	mysqlPort, err := lab.Port(ctx, "mysql", 3306)
	if err != nil {
		return nil, err
	}
	logPath := filepath.Join(lab.results, "capture-"+applier+".log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()
	sinkURI := fmt.Sprintf("mysql://root:%s@127.0.0.1:%s/?time-zone=UTC", lab.password, mysqlPort)
	command := exec.CommandContext(ctx, binary, "postgres", "sync",
		"--pg-address", address,
		"--pg-database", labPostgresDatabase,
		"--pg-user", "postgres",
		"--pg-password-file", passwordFile,
		"--pg-sslmode", "disable",
		"--pg-consistent-snapshot",
		"--mapping", mapping,
		"--applier-name", applier,
		"--source-id", "postgres:"+applier,
		"--checkpoint-schema", schema,
		"--checkpoint-interval", "200ms",
	)
	command.Env = append(os.Environ(), "POSTGRES_APPLIER_SINK_URI="+sinkURI)
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		return nil, err
	}
	return &applierProcess{command: command, logPath: logPath}, nil
}

// PID returns the applier process id, or 0 once it exited.
func (p *applierProcess) PID() int {
	if p.command.Process == nil {
		return 0
	}
	return p.command.Process.Pid
}

// Stop sends SIGINT and waits, escalating to SIGKILL on timeout.
func (p *applierProcess) Stop() error {
	if p.command.Process == nil {
		return nil
	}
	_ = p.command.Process.Signal(os.Interrupt)
	done := make(chan error, 1)
	go func() { done <- p.command.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(35 * time.Second):
		_ = p.command.Process.Kill()
		return <-done
	}
}

// MSSQLPort opens a SQL Server client on an explicit loopback port.
func (c *Compose) MSSQLPort(ctx context.Context, port, database string) (*sql.DB, error) {
	c.t.Helper()
	if database == "" {
		// An empty database makes the driver fall back to the login default
		// (usually master), which silently connects to the wrong database.
		return nil, fmt.Errorf("MSSQLPort: database must not be empty")
	}
	u := url.URL{
		Scheme:   "sqlserver",
		User:     url.UserPassword("sa", c.password),
		Host:     "127.0.0.1:" + port,
		RawQuery: "database=" + url.QueryEscape(database) + "&encrypt=disable",
	}
	db, err := sql.Open("mssql", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	pingCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping mssql 127.0.0.1:%s: %w", port, err)
	}
	return db, nil
}

// scalarSQL reads one value; it is used to prove the target really is TiDB.
func scalarSQL(ctx context.Context, db *sql.DB, query string) (string, error) {
	var value sql.NullString
	if err := db.QueryRowContext(ctx, query).Scan(&value); err != nil {
		return "", err
	}
	return value.String, nil
}

// SyncHandle is a running ordinary-table sync. The engine keeps running after
// the snapshot to stream changes, so the caller starts it, polls the target,
// applies DML, then calls Stop.
type SyncHandle struct {
	cmd     *exec.Cmd
	file    *os.File
	done    chan error
	stop    sync.Once
	exitErr error
	Log     string
	Checks  []string
}

// WaitExit waits until the applier exits by itself and returns its error.
func (h *SyncHandle) WaitExit(ctx context.Context) error {
	select {
	case <-h.done:
		return h.exitErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Exited reports whether the applier has already exited, without blocking.
// Call ExitError only after Exited returns true: closing done publishes it.
func (h *SyncHandle) Exited() bool {
	select {
	case <-h.done:
		return true
	default:
		return false
	}
}

// ExitError is the applier's exit error, valid once Exited is true.
func (h *SyncHandle) ExitError() error { return h.exitErr }

// Stop kills the applier and waits for it to exit. It is idempotent so a
// scenario can crash the applier on purpose and still defer Stop.
func (h *SyncHandle) Stop() {
	h.stop.Do(func() {
		if h.cmd != nil && h.cmd.Process != nil {
			_ = h.cmd.Process.Kill()
		}
		if h.done != nil {
			select {
			case <-h.done:
			case <-time.After(20 * time.Second):
			}
		}
		if h.file != nil {
			_ = h.file.Close()
		}
	})
}

// buildDialectCommand assembles the applier command for a source dialect.
// Keep every flag in exactly one place so a change cannot miss a route.
func buildDialectCommand(ctx context.Context, lab *Compose, spec DialectSpec) (*exec.Cmd, *os.File, string, error) {
	passwordFile := filepath.Join(lab.results, "password")
	if spec.SourcePasswordFile != "" {
		passwordFile = spec.SourcePasswordFile
	} else if err := os.WriteFile(passwordFile, []byte(lab.password), 0o600); err != nil {
		return nil, nil, "", err
	}
	mapping := filepath.Join(lab.results, "mapping-"+spec.Applier+".json")
	body, err := json.Marshal(map[string]any{
		"tables": []map[string]string{{
			"source":        spec.SourceTable,
			"target_schema": trimSchema(spec.TargetTable),
			"target_table":  trimTable(spec.TargetTable),
		}},
	})
	if err != nil {
		return nil, nil, "", err
	}
	if err := os.WriteFile(mapping, body, 0o600); err != nil {
		return nil, nil, "", err
	}
	binary := os.Getenv(envBinary)
	if binary == "" {
		return nil, nil, "", fmt.Errorf("%s must point at the cdc-source binary", envBinary)
	}
	logPath := filepath.Join(lab.results, "sync-"+spec.Applier+".log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, nil, "", err
	}
	sinkURI := fmt.Sprintf("mysql://root:%s@127.0.0.1:%s/?time-zone=UTC", spec.TargetPassword, spec.TargetPort)
	var args []string
	var sinkEnv string
	switch spec.Source {
	case "mysql":
		args = []string{"mysql", "sync",
			"--mysql-address", "127.0.0.1:" + spec.SourcePort,
			"--mysql-user", "root",
			"--mysql-password-file", passwordFile,
			"--mysql-consistent-snapshot",
			"--mapping", mapping,
			"--applier-name", spec.Applier,
			"--source-id", "mysql:" + spec.Applier,
			"--checkpoint-schema", trimSchema(spec.TargetTable),
			"--checkpoint-interval", "500ms"}
		sinkEnv = "MYSQL_APPLIER_SINK_URI="
	case "pg":
		database := spec.SourceDatabase
		if database == "" {
			database = labPostgresDatabase
		}
		args = []string{"postgres", "sync",
			"--pg-address", "127.0.0.1:" + spec.SourcePort,
			"--pg-database", database,
			"--pg-user", "postgres",
			"--pg-password-file", passwordFile,
			"--pg-sslmode", "disable",
			"--pg-consistent-snapshot",
			"--mapping", mapping,
			"--applier-name", spec.Applier,
			"--source-id", "postgres:" + spec.Applier,
			"--checkpoint-schema", trimSchema(spec.TargetTable),
			"--checkpoint-interval", "500ms"}
		sinkEnv = "POSTGRES_APPLIER_SINK_URI="
	case "mssql":
		args = []string{"mssql", "sync",
			"--mssql-address", "127.0.0.1:" + spec.SourcePort,
			"--mssql-database", spec.SourceDatabase,
			"--mssql-user", "sa",
			"--mssql-tls", "skip-verify",
			"--mssql-password-file", passwordFile,
			"--snapshot", "auto",
			"--mapping", mapping,
			"--applier-name", spec.Applier,
			"--source-id", "mssql:" + spec.Applier,
			"--checkpoint-schema", trimSchema(spec.TargetTable),
			"--checkpoint-interval", "500ms"}
		sinkEnv = "MSSQL_APPLIER_SINK_URI="
	case "oracle":
		args = []string{"oracle", "sync",
			"--source", "logminer", "--oracle-flashback", "on",
			"--oracle-address", "127.0.0.1:" + spec.SourcePort,
			"--oracle-service", "FREE", "--oracle-pdb", "FREEPDB1",
			"--oracle-user", spec.SourceUser,
			"--oracle-password-file", passwordFile,
			"--mapping", mapping,
			"--applier-name", spec.Applier,
			"--source-id", "oracle:" + spec.Applier,
			"--checkpoint-schema", trimSchema(spec.TargetTable),
			"--checkpoint-interval", "500ms"}
		sinkEnv = "ORACLE_APPLIER_SINK_URI="
	default:
		_ = logFile.Close()
		return nil, nil, "", fmt.Errorf("buildDialectCommand: source %q not wired yet", spec.Source)
	}
	command := exec.CommandContext(ctx, binary, args...)
	command.Env = append(os.Environ(), sinkEnv+sinkURI)
	command.Stdout = logFile
	command.Stderr = logFile
	return command, logFile, logPath, nil
}

// startOrdinaryDialect starts the applier and returns a handle so the caller
// can observe the target, apply changes, then stop it.
func startOrdinaryDialect(ctx context.Context, lab *Compose, spec DialectSpec) (*SyncHandle, error) {
	lab.t.Helper()
	command, logFile, logPath, err := buildDialectCommand(ctx, lab, spec)
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start cdc-source %s sync: %w", spec.Source, err)
	}
	handle := &SyncHandle{cmd: command, file: logFile, done: make(chan error), Log: logPath,
		Checks: []string{"ordinary-table snapshot into " + spec.Target}}
	go func() {
		handle.exitErr = command.Wait()
		close(handle.done)
	}()
	return handle, nil
}
