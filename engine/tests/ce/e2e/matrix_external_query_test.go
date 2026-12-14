// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestTargetQueryFor pins the dialect rewrite: the corpus writes each case's
// query in the source dialect, but the runner compares against a TiDB target.
func TestTargetQueryFor(t *testing.T) {
	cases := []struct{ source, query, want string }{
		{"mysql", "SELECT `id` FROM `mx_ab`.`t`", "SELECT `id` FROM `mx_ab`.`t`"},
		{"pg", `SELECT "id" FROM "mx_ab"."t"`, "SELECT `id` FROM `mx_ab`.`t`"},
		{"mssql", "SELECT [customerid], [firstname] FROM {schema}.[customer] ORDER BY [customerid]",
			"SELECT `customerid`, `firstname` FROM {schema}.`customer` ORDER BY `customerid`"},
		{"oracle", `SELECT "invoicelineid", "unitprice" FROM {schema}."invoiceline" ORDER BY "invoicelineid"`,
			"SELECT `invoicelineid`, `unitprice` FROM {schema}.`invoiceline` ORDER BY `invoicelineid`"},
	}
	for _, c := range cases {
		if got := targetQueryFor(c.source, c.query); got != c.want {
			t.Errorf("%s query: got %q, want %q", c.source, got, c.want)
		}
	}
	if got, want := countQuery("mx_ab", "customer"), "SELECT COUNT(*) FROM `mx_ab`.`customer`"; got != want {
		t.Errorf("countQuery: got %q, want %q", got, want)
	}
}

// TestOracleTableRefs pins how the runner finds the table a DDL created: the
// ALTER must keep the quoted form, while the mapping uses the stored name.
func TestOracleTableRefs(t *testing.T) {
	cases := []struct{ ddl, ref, name string }{
		{"CREATE TABLE MX_AB12.\"invoiceline\" (\n  \"invoicelineid\" NUMBER NOT NULL)", `MX_AB12."invoiceline"`, "invoiceline"},
		{"create table MX_AB12.jobs (job_id NUMBER)", "MX_AB12.jobs", "jobs"},
		{"CREATE TABLE IF NOT EXISTS MX_AB12.\"MixedCase\" (id NUMBER)", `MX_AB12."MixedCase"`, "MixedCase"},
	}
	for _, c := range cases {
		ref, name, err := oracleTableRefs(c.ddl)
		if err != nil {
			t.Fatalf("%q: %v", c.ddl, err)
		}
		if ref != c.ref || name != c.name {
			t.Errorf("%q: ref=%q name=%q, want ref=%q name=%q", c.ddl, ref, name, c.ref, c.name)
		}
	}
	if _, _, err := oracleTableRefs("ALTER TABLE t ADD COLUMN x NUMBER"); err == nil {
		t.Error("a DDL without CREATE TABLE must be rejected")
	}
}

// TestWaitUntilOrExitFailsFast pins the pilot fix: a dead applier must fail a
// wait immediately, not after the full timeout (one bad case used to burn 10m).
func TestWaitUntilOrExitFailsFast(t *testing.T) {
	dead := make(chan error)
	close(dead)
	handle := &SyncHandle{done: dead, exitErr: errors.New("schema drift")}
	started := time.Now()
	err := waitUntilOrExit(context.Background(), 10*time.Minute, 10*time.Millisecond, handle,
		func() error { return errors.New("count never reaches the target") })
	if err == nil || !strings.Contains(err.Error(), "applier exited") {
		t.Fatalf("err = %v, want applier-exit failure", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("took %s, want an immediate failure", elapsed)
	}
}

// TestWaitUntilOrExitSucceeds proves the exit check does not mask a live wait.
func TestWaitUntilOrExitSucceeds(t *testing.T) {
	handle := &SyncHandle{done: make(chan error)}
	if err := waitUntilOrExit(context.Background(), time.Second, 10*time.Millisecond, handle,
		func() error { return nil }); err != nil {
		t.Fatalf("live applier wait failed: %v", err)
	}
}

// TestPGSlotName pins the slot the runner drops after each case.
func TestPGSlotName(t *testing.T) {
	if got, want := pgSlotName("pg2tidb|flow|chinook_pg.employee|update_only"), "ticdc_pg2tidb_flow_chinook_pg_employee_update_only"; got != want {
		t.Errorf("slot = %q, want %q", got, want)
	}
	long := strings.Repeat("a", 80)
	if got := pgSlotName(long); len(got) != 63 || !strings.HasPrefix(got, "ticdc_") {
		t.Errorf("long slot = %q (len %d), want ticdc_ prefix and 63 bytes", got, len(got))
	}
}

// TestTerminateSQL pins the Oracle fix: sqlplus exits 0 without executing a
// statement that has no ";" terminator.
func TestTerminateSQL(t *testing.T) {
	cases := map[string]string{
		"CREATE TABLE t (id NUMBER)":    "CREATE TABLE t (id NUMBER);",
		"CREATE TABLE t (id NUMBER);":   "CREATE TABLE t (id NUMBER);",
		"  insert into t values (1) \n": "insert into t values (1);",
		"":                              "",
	}
	for in, want := range cases {
		if got := terminateSQL(in); got != want {
			t.Errorf("terminateSQL(%q) = %q, want %q", in, got, want)
		}
	}
}
