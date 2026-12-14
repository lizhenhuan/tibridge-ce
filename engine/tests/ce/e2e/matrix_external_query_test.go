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
