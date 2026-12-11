// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"fmt"
	"sort"
	"strings"
)

// Table is an ordered snapshot of a table. Rows must already be sorted by
// primary key so a mismatch reports the first divergent row.
type Table struct {
	Columns []string
	Rows    [][]string
}

// Key returns the primary key of a row. Ordinary-table routes use a single
// integer primary key; the first column is that key by contract.
func (t Table) Key(row []string) string {
	if len(row) == 0 {
		return ""
	}
	return row[0]
}

func (t Table) keyed() (map[string][]string, error) {
	keyed := make(map[string][]string, len(t.Rows))
	for index, row := range t.Rows {
		if len(row) != len(t.Columns) {
			return nil, fmt.Errorf("row %d has %d values, expected %d", index, len(row), len(t.Columns))
		}
		key := t.Key(row)
		if _, exists := keyed[key]; exists {
			return nil, fmt.Errorf("duplicate primary key %q at row %d", key, index)
		}
		keyed[key] = row
	}
	return keyed, nil
}

// ConsistencyError reports a target that does not reproduce the source.
type ConsistencyError struct {
	Phase    string
	Problems []string
}

func (e *ConsistencyError) Error() string {
	return fmt.Sprintf("%s: %s", e.Phase, strings.Join(e.Problems, "; "))
}

// Summary is the machine-readable result recorded in the run report.
type Summary struct {
	Phase      string   `json:"phase"`
	Rows       int      `json:"rows"`
	Columns    []string `json:"columns"`
	Consistent bool     `json:"consistent"`
}

func sample(keys []string, limit int) string {
	if len(keys) > limit {
		keys = keys[:limit]
	}
	return strings.Join(keys, ", ")
}

// AssertConsistent fails unless the target reproduces the source row for row.
// It is the missing half of the smoke scripts, which only ever compare counts.
func AssertConsistent(phase string, source, target Table) (Summary, error) {
	if len(source.Columns) != len(target.Columns) {
		return Summary{}, &ConsistencyError{Phase: phase, Problems: []string{
			fmt.Sprintf("column count: source %d target %d", len(source.Columns), len(target.Columns)),
		}}
	}
	for index := range source.Columns {
		if source.Columns[index] != target.Columns[index] {
			return Summary{}, &ConsistencyError{Phase: phase, Problems: []string{
				fmt.Sprintf("column %d: source %q target %q", index, source.Columns[index], target.Columns[index]),
			}}
		}
	}
	sourceRows, err := source.keyed()
	if err != nil {
		return Summary{}, &ConsistencyError{Phase: phase, Problems: []string{"source fixture: " + err.Error()}}
	}
	targetRows, err := target.keyed()
	if err != nil {
		// A duplicate on the target is exactly the crash/restart failure this
		// package exists to catch, so it is reported as drift, not as a bug.
		return Summary{}, &ConsistencyError{Phase: phase, Problems: []string{"target: " + err.Error()}}
	}
	var missing, extra, changed []string
	for key, row := range sourceRows {
		other, ok := targetRows[key]
		if !ok {
			missing = append(missing, key)
			continue
		}
		if !equalRow(row, other) {
			changed = append(changed, fmt.Sprintf("%s: source=%v target=%v", key, row, other))
		}
	}
	for key := range targetRows {
		if _, ok := sourceRows[key]; !ok {
			extra = append(extra, key)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	sort.Strings(changed)

	var problems []string
	if len(missing) > 0 {
		problems = append(problems, fmt.Sprintf("%d row(s) missing on target: %s", len(missing), sample(missing, 5)))
	}
	if len(extra) > 0 {
		problems = append(problems, fmt.Sprintf("%d row(s) only on target: %s", len(extra), sample(extra, 5)))
	}
	if len(changed) > 0 {
		problems = append(problems, fmt.Sprintf("%d row(s) differ: %s", len(changed), sample(changed, 5)))
	}
	if len(problems) > 0 {
		return Summary{}, &ConsistencyError{Phase: phase, Problems: problems}
	}
	return Summary{Phase: phase, Rows: len(source.Rows), Columns: append([]string(nil), source.Columns...), Consistent: true}, nil
}

func equalRow(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

// AssertNoDuplicateKeys guards the crash/restart path: a resumed capture must
// not re-apply a row it already wrote.
func AssertNoDuplicateKeys(phase string, table Table) error {
	seen := make(map[string]bool, len(table.Rows))
	var duplicates []string
	for _, row := range table.Rows {
		key := table.Key(row)
		if seen[key] {
			duplicates = append(duplicates, key)
		}
		seen[key] = true
	}
	if len(duplicates) > 0 {
		sort.Strings(duplicates)
		return &ConsistencyError{Phase: phase, Problems: []string{
			"duplicate primary key(s) on target after restart: " + sample(duplicates, 5),
		}}
	}
	return nil
}

// AssertMonotonicCheckpoint fails when a resumed capture moves its checkpoint
// backwards. checkpoints is the ordered list of commit_seq values read from
// the target checkpoint table.
func AssertMonotonicCheckpoint(phase string, checkpoints []uint64) error {
	for index := 1; index < len(checkpoints); index++ {
		if checkpoints[index] < checkpoints[index-1] {
			return &ConsistencyError{Phase: phase, Problems: []string{
				fmt.Sprintf("checkpoint moved backwards at %d: %d < %d", index, checkpoints[index], checkpoints[index-1]),
			}}
		}
	}
	return nil
}
