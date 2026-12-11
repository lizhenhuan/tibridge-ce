// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"errors"
	"strings"
	"testing"
)

func table(columns ...string) Table { return Table{Columns: columns} }

func withRows(t Table, rows ...[]string) Table {
	t.Rows = rows
	return t
}

func TestAssertConsistentAcceptsIdenticalTables(t *testing.T) {
	t.Parallel()
	source := withRows(table("id", "note"), []string{"1", "a"}, []string{"2", ""}, []string{"3", "c"})
	target := withRows(table("id", "note"), []string{"1", "a"}, []string{"2", ""}, []string{"3", "c"})
	summary, err := AssertConsistent("initial-copy", source, target)
	if err != nil {
		t.Fatalf("AssertConsistent() = %v, want nil", err)
	}
	if !summary.Consistent || summary.Rows != 3 {
		t.Fatalf("summary = %+v, want 3 consistent rows", summary)
	}
	if summary.Phase != "initial-copy" {
		t.Fatalf("phase = %q, want initial-copy", summary.Phase)
	}
}

func TestAssertConsistentReportsMissingRows(t *testing.T) {
	t.Parallel()
	source := withRows(table("id", "note"), []string{"1", "a"}, []string{"2", "b"})
	target := withRows(table("id", "note"), []string{"1", "a"})
	_, err := AssertConsistent("post-restart", source, target)
	assertProblem(t, err, "post-restart", "1 row(s) missing on target", "2")
}

func TestAssertConsistentReportsExtraRows(t *testing.T) {
	t.Parallel()
	source := withRows(table("id", "note"), []string{"1", "a"})
	target := withRows(table("id", "note"), []string{"1", "a"}, []string{"9", "ghost"})
	_, err := AssertConsistent("post-restart", source, target)
	assertProblem(t, err, "post-restart", "1 row(s) only on target", "9")
}

func TestAssertConsistentReportsChangedValues(t *testing.T) {
	t.Parallel()
	source := withRows(table("id", "note"), []string{"1", "a"})
	target := withRows(table("id", "note"), []string{"1", "wrong"})
	_, err := AssertConsistent("drift", source, target)
	assertProblem(t, err, "drift", "1 row(s) differ", "source=[1 a]", "target=[1 wrong]")
}

func TestAssertConsistentRejectsColumnMismatch(t *testing.T) {
	t.Parallel()
	_, err := AssertConsistent("schema", table("id", "note"), table("id", "other"))
	assertProblem(t, err, "schema", `column 1: source "note" target "other"`)
}

func TestAssertConsistentRejectsDuplicateSourceKey(t *testing.T) {
	t.Parallel()
	source := withRows(table("id", "note"), []string{"1", "a"}, []string{"1", "b"})
	_, err := AssertConsistent("fixture", source, source)
	assertProblem(t, err, "fixture", "source fixture: duplicate primary key")
}

func TestAssertConsistentTreatsDuplicateTargetKeyAsDrift(t *testing.T) {
	t.Parallel()
	source := withRows(table("id", "note"), []string{"1", "a"})
	target := withRows(table("id", "note"), []string{"1", "a"}, []string{"1", "a"})
	_, err := AssertConsistent("post-restart", source, target)
	assertProblem(t, err, "post-restart", "target: duplicate primary key")
}

func TestAssertConsistentRejectsRaggedRows(t *testing.T) {
	t.Parallel()
	source := withRows(table("id", "note"), []string{"1"})
	_, err := AssertConsistent("fixture", source, source)
	assertProblem(t, err, "fixture", "row 0 has 1 values, expected 2")
}

func TestAssertNoDuplicateKeys(t *testing.T) {
	t.Parallel()
	clean := withRows(table("id", "note"), []string{"1", "a"}, []string{"2", "b"})
	if err := AssertNoDuplicateKeys("restart", clean); err != nil {
		t.Fatalf("AssertNoDuplicateKeys() = %v, want nil", err)
	}
	duplicated := withRows(table("id", "note"), []string{"1", "a"}, []string{"1", "a"}, []string{"2", "b"})
	assertProblem(t, AssertNoDuplicateKeys("restart", duplicated), "restart", "duplicate primary key(s) on target after restart: 1")
}

func TestAssertMonotonicCheckpoint(t *testing.T) {
	t.Parallel()
	if err := AssertMonotonicCheckpoint("resume", []uint64{10, 10, 12}); err != nil {
		t.Fatalf("AssertMonotonicCheckpoint() = %v, want nil for a flat or rising sequence", err)
	}
	if err := AssertMonotonicCheckpoint("resume", nil); err != nil {
		t.Fatalf("AssertMonotonicCheckpoint() = %v, want nil for an empty sequence", err)
	}
	assertProblem(t, AssertMonotonicCheckpoint("resume", []uint64{10, 9}), "resume", "checkpoint moved backwards at 1: 9 < 10")
}

func assertProblem(t *testing.T, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want one containing %q", want)
	}
	var consistency *ConsistencyError
	if !errors.As(err, &consistency) {
		t.Fatalf("error %T = %v, want *ConsistencyError", err, err)
	}
	message := err.Error()
	for _, fragment := range want {
		if !strings.Contains(message, fragment) {
			t.Fatalf("error %q does not contain %q", message, fragment)
		}
	}
}
