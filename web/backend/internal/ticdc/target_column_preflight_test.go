// Copyright 2026 TenSafe, Inc.

package ticdc

import (
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// sqlServerUnicodeTargetChecks warns about existing SQL Server target columns
// whose collation cannot store supplementary characters. It is advisory — it
// never fails the start — so the two things worth locking are that a legacy
// collation is named, and that a catalog failure is reported instead of
// silently producing no warning.

func unicodeSourceChecks(source string, columns ...oracleColumn) []Check {
	return []Check{{oracleOutputColumns: &oracleOutputMetadata{source: source, columns: columns}}}
}

func TestSQLServerUnicodeTargetChecksWarnsAboutLegacyCollation(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	objects := []Object{{Source: "APP.LEGACY", TargetSchema: "app", TargetTable: "legacy"}}
	// NAME is a legacy collation (version 1, no _SC); NOTE supports supplementary characters.
	mock.ExpectQuery("COLLATIONPROPERTY").WithArgs("app", "legacy").
		WillReturnRows(sqlmock.NewRows([]string{"name", "collation", "version"}).
			AddRow("NAME", "SQL_Latin1_General_CP1_CI_AS", 1).
			AddRow("NOTE", "Latin1_General_100_CI_AS_SC", 3))
	checks := sqlServerUnicodeTargetChecks(ctx, conn, objects, unicodeSourceChecks("APP.LEGACY",
		oracleColumn{name: "NAME", typ: "NVARCHAR2"}, oracleColumn{name: "NOTE", typ: "NVARCHAR2"}))
	if len(checks) != 1 {
		t.Fatalf("expected one warning, got %+v", checks)
	}
	if !checks[0].OK || checks[0].Level != CheckWarning {
		t.Fatalf("the check must stay advisory: %+v", checks[0])
	}
	if !strings.Contains(checks[0].Detail, "app.legacy.NAME") || strings.Contains(checks[0].Detail, "app.legacy.NOTE") {
		t.Fatalf("only the legacy collation may be named: %q", checks[0].Detail)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// A supported collation everywhere means no warning at all — not an empty one.
func TestSQLServerUnicodeTargetChecksStaysSilentWhenAllSupported(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	objects := []Object{{Source: "APP.OK", TargetSchema: "app", TargetTable: "ok"}}
	mock.ExpectQuery("COLLATIONPROPERTY").WithArgs("app", "ok").
		WillReturnRows(sqlmock.NewRows([]string{"name", "collation", "version"}).
			AddRow("NAME", "Latin1_General_100_CI_AS_SC", 3))
	if checks := sqlServerUnicodeTargetChecks(ctx, conn, objects, unicodeSourceChecks("APP.OK", oracleColumn{name: "NAME", typ: "NVARCHAR2"})); checks != nil {
		t.Fatalf("expected no warning, got %+v", checks)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// No Oracle output metadata means there is nothing to compare against; the
// catalog must not be queried at all.
func TestSQLServerUnicodeTargetChecksSkipsWithoutSourceMetadata(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	objects := []Object{{Source: "APP.X", TargetSchema: "app", TargetTable: "x"}}
	if checks := sqlServerUnicodeTargetChecks(ctx, conn, objects, nil); checks != nil {
		t.Fatalf("expected no warning without source metadata, got %+v", checks)
	}
}

// A failing catalog read must be reported. Staying silent here would tell the
// user the target is clean when it was never inspected.
func TestSQLServerUnicodeTargetChecksReportsCatalogFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	objects := []Object{{Source: "APP.DOWN", TargetSchema: "app", TargetTable: "down"}}
	mock.ExpectQuery("COLLATIONPROPERTY").WithArgs("app", "down").
		WillReturnError(errors.New("dial tcp: connection refused"))
	checks := sqlServerUnicodeTargetChecks(ctx, conn, objects, unicodeSourceChecks("APP.DOWN", oracleColumn{name: "NAME", typ: "NVARCHAR2"}))
	if len(checks) != 1 {
		t.Fatalf("expected the catalog failure to be reported, got %+v", checks)
	}
	if !strings.Contains(checks[0].Detail, "未能完成 app.down 的目录检查") {
		t.Fatalf("failure detail does not name the object: %q", checks[0].Detail)
	}
	// A catalog read failure must stay a non-blocking warning; if it ever becomes
	// an error the start path silently changes behaviour.
	if !checks[0].OK || checks[0].Level != CheckWarning {
		t.Fatalf("catalog failure must stay a warning, got OK=%v Level=%q", checks[0].OK, checks[0].Level)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// An ignored or renamed column must not be reported under its source name.
func TestSQLServerUnicodeTargetChecksHonoursColumnMapping(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	objects := []Object{{
		Source: "APP.MAPPED", TargetSchema: "app", TargetTable: "mapped",
		Columns:       map[string]string{"LEGACY_NAME": "RENAMED"},
		IgnoreColumns: []string{"DROPPED"},
	}}
	mock.ExpectQuery("COLLATIONPROPERTY").WithArgs("app", "mapped").
		WillReturnRows(sqlmock.NewRows([]string{"name", "collation", "version"}).
			AddRow("LEGACY_NAME", "SQL_Latin1_General_CP1_CI_AS", 1).
			AddRow("RENAMED", "SQL_Latin1_General_CP1_CI_AS", 1))
	checks := sqlServerUnicodeTargetChecks(ctx, conn, objects, unicodeSourceChecks("APP.MAPPED",
		oracleColumn{name: "LEGACY_NAME", typ: "NVARCHAR2"}, oracleColumn{name: "DROPPED", typ: "NVARCHAR2"}))
	if len(checks) != 1 {
		t.Fatalf("expected one warning, got %+v", checks)
	}
	if !strings.Contains(checks[0].Detail, "app.mapped.RENAMED") {
		t.Fatalf("the mapped target column must be reported: %q", checks[0].Detail)
	}
	if strings.Contains(checks[0].Detail, "LEGACY_NAME") || strings.Contains(checks[0].Detail, "DROPPED") {
		t.Fatalf("source-only names leaked into the warning: %q", checks[0].Detail)
	}
}
