// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	// The engine already depends on pgx/v5; its database/sql adapter keeps the
	// lab on one PostgreSQL driver instead of adding lib/pq to go.mod.
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
)

// Lab describes one isolated compose project. Every scenario creates its own
// project so a failed run never leaks into the next one.
type Lab struct {
	t         *testing.T
	project   string
	compose   string
	password  string
	results   string
	binary    string
	webBinary string
}

// Env names. They are read once by RequireLab so a missing lab fails with one
// actionable message instead of a cascade of connection errors.
const (
	envLab      = "TIBRIDGE_E2E_LAB"
	envBinary   = "TIBRIDGE_E2E_BINARY"
	envWeb      = "TIBRIDGE_E2E_WEB"
	envProject  = "TIBRIDGE_E2E_PROJECT"
	envPassword = "CE_LAB_PASSWORD"
	envResults  = "TIBRIDGE_E2E_RESULTS"
	envEngine   = "TIBRIDGE_E2E_ENGINE_DIR"
)

// RequireLab skips the calling test unless the lab is configured, and returns
// the resolved lab. Call it at the top of every scenario.
func RequireLab(t *testing.T) *Lab {
	t.Helper()
	if os.Getenv(envLab) != "1" {
		t.Skip("set " + envLab + "=1 to run end-to-end failure scenarios against a compose lab")
	}
	password := os.Getenv(envPassword)
	if password == "" {
		t.Fatalf("%s must hold the lab password", envPassword)
	}
	binary := os.Getenv(envBinary)
	if binary == "" {
		t.Fatalf("%s must point at the cdc-source binary built by `make ce_tables`", envBinary)
	}
	if _, err := os.Stat(binary); err != nil {
		t.Fatalf("%s: %v", binary, err)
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
	compose, err := filepath.Abs("../ordinary-tables/compose.yaml")
	if err != nil {
		t.Fatalf("resolve compose file: %v", err)
	}
	if _, err := os.Stat(compose); err != nil {
		t.Fatalf("compose file %s: %v", compose, err)
	}
	return &Lab{
		t:         t,
		project:   project,
		compose:   compose,
		password:  password,
		results:   results,
		binary:    binary,
		webBinary: os.Getenv(envWeb),
	}
}

// Docker runs a compose subcommand and returns trimmed stdout. The lab
// password is redacted from every diagnostic.
func (l *Lab) Docker(ctx context.Context, args ...string) (string, error) {
	l.t.Helper()
	command := append([]string{"compose", "-p", l.project, "-f", l.compose}, args...)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", command...)
	cmd.Env = append(os.Environ(), envPassword+"="+l.password)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, l.redact(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (l *Lab) redact(message string) string {
	if l.password == "" {
		return message
	}
	return strings.ReplaceAll(message, l.password, "[redacted]")
}

// Port returns the loopback port a compose service published for a container
// port. The compose file only binds 127.0.0.1, so this never exposes a lab.
func (l *Lab) Port(ctx context.Context, service string, containerPort int) (string, error) {
	l.t.Helper()
	out, err := l.Docker(ctx, "port", service, strconv.Itoa(containerPort))
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 1 {
		return "", fmt.Errorf("service %s published %d addresses for port %d, want exactly one loopback address", service, len(lines), containerPort)
	}
	host, port, err := net.SplitHostPort(strings.TrimSpace(lines[0]))
	if err != nil {
		return "", fmt.Errorf("parse %q: %w", lines[0], err)
	}
	if host != "127.0.0.1" && host != "::1" && host != "localhost" && host != "0.0.0.0" {
		return "", fmt.Errorf("service %s is published on %q, want loopback only", service, host)
	}
	return port, nil
}

// MySQL opens a client connection to the lab MySQL service.
func (l *Lab) MySQL(ctx context.Context, database string) (*sql.DB, error) {
	l.t.Helper()
	port, err := l.Port(ctx, "mysql", 3306)
	if err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("root:%s@tcp(127.0.0.1:%s)/%s?parseTime=false&multiStatements=true", l.password, port, database)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	pingCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping lab mysql: %w", err)
	}
	return db, nil
}

// Snapshot reads every row of a table ordered by its primary key, so a
// mismatch reports the first divergent row.
func Snapshot(ctx context.Context, db *sql.DB, query string, columns int) (Table, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return Table{}, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return Table{}, err
	}
	if len(names) != columns {
		return Table{}, fmt.Errorf("%q returned %d columns, want %d", query, len(names), columns)
	}
	table := Table{Columns: names}
	for rows.Next() {
		values := make([]sql.NullString, columns)
		targets := make([]any, columns)
		for index := range values {
			targets[index] = &values[index]
		}
		if err := rows.Scan(targets...); err != nil {
			return Table{}, err
		}
		row := make([]string, columns)
		for index, value := range values {
			if value.Valid {
				row[index] = value.String
			}
		}
		table.Rows = append(table.Rows, row)
	}
	return table, rows.Err()
}

// WriteReport records the machine-readable result of a scenario next to the
// captured logs, mirroring result.json from the Python smoke scripts.
func (l *Lab) WriteReport(name string, report any) error {
	path := filepath.Join(l.results, name+".json")
	body, err := jsonMarshal(report)
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o600)
}
