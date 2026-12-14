// Copyright 2026 TenSafe, Inc.

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestTypeMatrixCatalogue keeps the data-driven catalogue honest: every case ID
// must be unique, every type must declare at least one boundary value, and the
// literals must not be empty. It also prints the case count and, when
// TIBRIDGE_E2E_MATRIX_OUT is set, writes a CSV the lab runner can consume.
func TestTypeMatrixCatalogue(t *testing.T) {
	sources := TypeMatrix()
	if len(sources) == 0 {
		t.Fatal("type matrix is empty")
	}
	seenCase := map[string]bool{}
	for _, source := range sources {
		if source.ID == "" {
			t.Fatal("source with empty ID")
		}
		if len(source.Types) == 0 {
			t.Fatalf("source %s has no types", source.ID)
		}
		seenType := map[string]bool{}
		for _, typ := range source.Types {
			if typ.ID == "" || typ.DDL == "" {
				t.Fatalf("source %s has a type with empty ID or DDL: %+v", source.ID, typ)
			}
			if seenType[typ.ID] {
				t.Fatalf("source %s declares type %q twice", source.ID, typ.ID)
			}
			seenType[typ.ID] = true
			if len(typ.Values) == 0 {
				t.Fatalf("type %s.%s has no boundary values", source.ID, typ.ID)
			}
			for _, value := range typ.Values {
				caseID := source.ID + "." + typ.ID + "." + value.ID
				if value.ID == "" || value.Literal == "" {
					t.Fatalf("type %s.%s has an empty value: %+v", source.ID, typ.ID, value)
				}
				if seenCase[caseID] {
					t.Fatalf("case %q is declared twice", caseID)
				}
				seenCase[caseID] = true
			}
		}
	}

	count := MatrixCaseCount()
	if count != len(seenCase) {
		t.Fatalf("MatrixCaseCount()=%d but the catalogue holds %d unique cases", count, len(seenCase))
	}
	t.Logf("type matrix: %d sources, %d types, %d cases", len(sources), countTypes(sources), count)
	t.Logf("schema matrix: %d shapes; reverse matrix: %d cases", SchemaCaseCount(), ReverseCaseCount())
	t.Logf("grand total: %d cases", count+SchemaCaseCount()+ReverseCaseCount())

	validateSchemaMatrix(t)
	validateReverseMatrix(t)

	if out := os.Getenv("TIBRIDGE_E2E_MATRIX_OUT"); out != "" {
		if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
			t.Fatalf("create matrix output dir: %v", err)
		}
		body := "source,type,ddl,value_id,literal\n"
		for _, source := range sources {
			for _, typ := range source.Types {
				for _, value := range typ.Values {
					body += fmt.Sprintf("%s,%s,%q,%s,%q\n", source.ID, typ.ID, typ.DDL, value.ID, value.Literal)
					_ = value
				}
			}
		}
		if err := os.WriteFile(out, []byte(body), 0o600); err != nil {
			t.Fatalf("write matrix csv: %v", err)
		}
		t.Logf("wrote %s", out)
	}
}

func countTypes(sources []MatrixSource) int {
	total := 0
	for _, source := range sources {
		total += len(source.Types)
	}
	return total
}

func validateSchemaMatrix(t *testing.T) {
	t.Helper()
	seen := map[string]bool{}
	for _, schema := range SchemaMatrix() {
		if schema.ID == "" || schema.Description == "" {
			t.Fatalf("schema entry with empty ID or description: %+v", schema)
		}
		if seen[schema.ID] {
			t.Fatalf("schema %q is declared twice", schema.ID)
		}
		seen[schema.ID] = true
		if len(schema.Columns) == 0 {
			t.Fatalf("schema %s has no columns", schema.ID)
		}
		if !schema.ExpectRejected && len(schema.PrimaryKey) == 0 {
			t.Fatalf("schema %s has no primary key but is not marked rejected", schema.ID)
		}
		if schema.FillerColumns < 0 {
			t.Fatalf("schema %s has a negative filler count", schema.ID)
		}
	}
}

func validateReverseMatrix(t *testing.T) {
	t.Helper()
	seenTarget := map[string]bool{}
	seenCase := map[string]bool{}
	for _, target := range ReverseMatrix() {
		if target.ID == "" {
			t.Fatal("reverse target with empty ID")
		}
		if seenTarget[target.ID] {
			t.Fatalf("reverse target %q is declared twice", target.ID)
		}
		seenTarget[target.ID] = true
		if target.PrimaryKeyTiDB == "" || target.PrimaryKeyTarget == "" {
			t.Fatalf("reverse target %s has no primary key pair", target.ID)
		}
		if len(target.Types) == 0 {
			t.Fatalf("reverse target %s has no types", target.ID)
		}
		for _, typ := range target.Types {
			if typ.ID == "" || typ.TiDBDDL == "" || typ.TargetDDL == "" {
				t.Fatalf("reverse target %s has an incomplete type: %+v", target.ID, typ)
			}
			if len(typ.Values) == 0 {
				t.Fatalf("reverse type %s.%s has no values", target.ID, typ.ID)
			}
			for _, value := range typ.Values {
				caseID := target.ID + "." + typ.ID + "." + value.ID
				if value.ID == "" || value.Literal == "" {
					t.Fatalf("reverse type %s.%s has an empty value", target.ID, typ.ID)
				}
				if seenCase[caseID] {
					t.Fatalf("reverse case %q is declared twice", caseID)
				}
				seenCase[caseID] = true
			}
		}
	}
	if ReverseCaseCount() != len(seenCase) {
		t.Fatalf("ReverseCaseCount()=%d but the catalogue holds %d cases", ReverseCaseCount(), len(seenCase))
	}
}
