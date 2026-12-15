// Copyright 2026 TenSafe, Inc.

package mysqlbinlog

import "testing"

// TestFoldColumnTypeCase keeps ENUM/SET labels intact while folding the type
// name: label case is data, and lower-casing it broke a valid target.
func TestFoldColumnTypeCase(t *testing.T) {
	cases := map[string]string{
		"ENUM('M','F')":                     "enum('M','F')",
		"enum('m','f')":                     "enum('m','f')",
		"SET('A,B','O''Brien')":             "set('A,B','O''Brien')",
		"VARCHAR(32) CHARACTER SET utf8mb4": "varchar(32) character set utf8mb4",
		"enum('中文','x')":                    "enum('中文','x')",
	}
	for in, want := range cases {
		if got := foldColumnTypeCase(in); got != want {
			t.Errorf("foldColumnTypeCase(%q) = %q, want %q", in, got, want)
		}
	}
}
