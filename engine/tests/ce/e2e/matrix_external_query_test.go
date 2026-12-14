// Copyright 2026 TenSafe, Inc.

package e2e

import "testing"

// TestTargetQueryFor pins the dialect rewrite: the corpus writes each case's
// query in the source dialect, but the runner compares against a TiDB target.
func TestTargetQueryFor(t *testing.T) {
	cases := []struct{ source, query, want string }{
		{"mysql", "SELECT `id` FROM `mx_ab`.`t`", "SELECT `id` FROM `mx_ab`.`t`"},
		{"pg", `SELECT "id" FROM "mx_ab"."t"`, `SELECT "id" FROM "mx_ab"."t"`},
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
