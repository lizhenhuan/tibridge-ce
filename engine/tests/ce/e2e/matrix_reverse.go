// Copyright 2026 TenSafe, Inc.

package e2e

// ReverseMatrix is the data-driven catalogue for TiDB -> external targets. Each
// entry pairs a TiDB source column with the pre-created target column, because
// the reverse routes write into tables the DBA creates first. The runner builds
// the TiDB table, creates the target table, starts the native changefeed and
// compares both sides row by row after insert/update/delete.
type MatrixTargetType struct {
	// ID is stable and unique within its target.
	ID string
	// TiDBDDL is the source column definition.
	TiDBDDL string
	// TargetDDL is the pre-created target column definition.
	TargetDDL string
	// Values are boundary literals valid for the TiDB source.
	Values []MatrixValue
}

type MatrixTarget struct {
	ID string
	// PrimaryKeyDDL is the source key and its target counterpart, kept as a
	// pair so a mismatch is visible in one place.
	PrimaryKeyTiDB   string
	PrimaryKeyTarget string
	Types            []MatrixTargetType
}

func tidbValues(prefix string, literals ...string) []MatrixValue {
	out := make([]MatrixValue, 0, len(literals))
	for index, literal := range literals {
		out = append(out, MatrixValue{ID: prefix + "." + itoa(index), Literal: literal})
	}
	return out
}

// ReverseMatrix covers TiDB -> PostgreSQL, TiDB -> Oracle and TiDB -> SQL
// Server. It follows the pre-created-table contract in COMPATIBILITY.md.
func ReverseMatrix() []MatrixTarget {
	return []MatrixTarget{
		{
			ID:               "postgres",
			PrimaryKeyTiDB:   "id INTEGER NOT NULL",
			PrimaryKeyTarget: "id INTEGER NOT NULL",
			Types: []MatrixTargetType{
				{ID: "integer", TiDBDDL: "INT", TargetDDL: "INTEGER", Values: tidbValues("integer", "0", "2147483647", "-2147483648", "NULL")},
				{ID: "bigint", TiDBDDL: "BIGINT", TargetDDL: "BIGINT", Values: tidbValues("bigint", "0", "9223372036854775807", "-9223372036854775808", "NULL")},
				{ID: "varchar32", TiDBDDL: "VARCHAR(32)", TargetDDL: "VARCHAR(32)", Values: tidbValues("varchar32", "'abc'", "''", "'中文测试'", "'emoji😀'", "NULL")},
				{ID: "numeric18_5", TiDBDDL: "DECIMAL(18,5)", TargetDDL: "NUMERIC(18,5)", Values: tidbValues("numeric18_5", "0", "0.00001", "-0.00001", "1234567890123.45678", "NULL")},
				{ID: "varbinary8", TiDBDDL: "VARBINARY(8)", TargetDDL: "BYTEA", Values: tidbValues("varbinary8", "X'00'", "X'DEADBEEF'", "NULL")},
				{ID: "date", TiDBDDL: "DATE", TargetDDL: "DATE", Values: tidbValues("date", "'0001-01-01'", "'9999-12-31'", "NULL")},
				{ID: "datetime6", TiDBDDL: "DATETIME(6)", TargetDDL: "TIMESTAMP(6)", Values: tidbValues("datetime6", "'1970-01-01 00:00:00.000000'", "'9999-12-31 23:59:59.999999'", "NULL")},
			},
		},
		{
			ID:               "oracle",
			PrimaryKeyTiDB:   "id BIGINT NOT NULL",
			PrimaryKeyTarget: "id NUMBER(10,0) NOT NULL",
			Types: []MatrixTargetType{
				{ID: "number10", TiDBDDL: "BIGINT", TargetDDL: "NUMBER(10,0)", Values: tidbValues("number10", "0", "2147483647", "-2147483648", "NULL")},
				{ID: "number18_5", TiDBDDL: "DECIMAL(18,5)", TargetDDL: "NUMBER(18,5)", Values: tidbValues("number18_5", "0", "0.00001", "-0.00001", "1234567890123.45678", "NULL")},
				{ID: "varchar2_32", TiDBDDL: "VARCHAR(32)", TargetDDL: "VARCHAR2(32 CHAR)", Values: tidbValues("varchar2_32", "'abc'", "''", "'中文测试'", "NULL")},
				{ID: "raw8", TiDBDDL: "VARBINARY(8)", TargetDDL: "RAW(8)", Values: tidbValues("raw8", "X'00'", "X'DEADBEEF'", "NULL")},
				{ID: "date", TiDBDDL: "DATE", TargetDDL: "DATE", Values: tidbValues("date", "'0001-01-01'", "'9999-12-31'", "NULL")},
				{ID: "datetime6", TiDBDDL: "DATETIME(6)", TargetDDL: "TIMESTAMP(6)", Values: tidbValues("datetime6", "'1970-01-01 00:00:00.000000'", "'2026-12-31 23:59:59.999999'", "NULL")},
			},
		},
		{
			ID:               "mssql",
			PrimaryKeyTiDB:   "id INT NOT NULL",
			PrimaryKeyTarget: "id INT NOT NULL",
			Types: []MatrixTargetType{
				{ID: "int", TiDBDDL: "INT", TargetDDL: "INT", Values: tidbValues("int", "0", "2147483647", "-2147483648", "NULL")},
				{ID: "bigint", TiDBDDL: "BIGINT", TargetDDL: "BIGINT", Values: tidbValues("bigint", "0", "9223372036854775807", "-9223372036854775808", "NULL")},
				{ID: "decimal12_2", TiDBDDL: "DECIMAL(12,2)", TargetDDL: "DECIMAL(12,2)", Values: tidbValues("decimal12_2", "0", "0.01", "-0.01", "9999999999.99", "NULL")},
				{ID: "nvarchar64", TiDBDDL: "VARCHAR(64)", TargetDDL: "NVARCHAR(64)", Values: tidbValues("nvarchar64", "'abc'", "''", "'中文测试'", "'emoji😀'", "NULL")},
				{ID: "varbinary16", TiDBDDL: "VARBINARY(16)", TargetDDL: "VARBINARY(16)", Values: tidbValues("varbinary16", "X'00'", "X'DEADBEEF'", "NULL")},
				{ID: "date", TiDBDDL: "DATE", TargetDDL: "DATE", Values: tidbValues("date", "'0001-01-01'", "'9999-12-31'", "NULL")},
				{ID: "datetime2_7", TiDBDDL: "DATETIME(6)", TargetDDL: "DATETIME2(7)", Values: tidbValues("datetime2_7", "'1970-01-01 00:00:00.000000'", "'9999-12-31 23:59:59.999999'", "NULL")},
			},
		},
	}
}

// ReverseCaseCount counts one case per (target, type, value) pair.
func ReverseCaseCount() int {
	total := 0
	for _, target := range ReverseMatrix() {
		for _, typ := range target.Types {
			total += len(typ.Values)
		}
	}
	return total
}
