// Copyright 2026 TenSafe, Inc.

package e2e

// TypeMatrix is the data-driven catalogue of cross-database type cases. Every
// entry is one source column definition plus the boundary literals that must
// survive a snapshot and an incremental write unchanged. The runner creates one
// table per MatrixType, inserts one row per MatrixValue, syncs it into TiDB and
// compares the target row by row with the source.
//
// The catalogue is intentionally data-only: the same list drives the Oracle,
// SQL Server and PostgreSQL adapters, so adding a type never means writing a
// new test function.
type MatrixValue struct {
	// ID is stable and unique within its type; it appears in result.json and
	// in failure reports.
	ID string
	// Literal is the SQL expression inserted into the source column, already
	// valid for that dialect (for example "'9223372036854775807'").
	Literal string
}

type MatrixType struct {
	// ID is stable and unique within its source.
	ID string
	// DDL is the source column type, for example "NUMBER(18,5)".
	DDL string
	// Values are the boundary literals exercised for this type.
	Values []MatrixValue
}

type MatrixSource struct {
	ID    string
	Types []MatrixType
}

func values(prefix string, literals ...string) []MatrixValue {
	out := make([]MatrixValue, 0, len(literals))
	for index, literal := range literals {
		out = append(out, MatrixValue{ID: prefix + "." + itoa(index), Literal: literal})
	}
	return out
}

func itoa(value int) string {
	if value < 10 {
		return string(rune('0' + value))
	}
	return itoa(value/10) + string(rune('0'+value%10))
}

// OracleMatrix covers NUMBER precision/scale extremes, character length and
// padding, temporal values with and without time zone, and binary/LOB columns.
func OracleMatrix() []MatrixType {
	return []MatrixType{
		{ID: "number1", DDL: "NUMBER(1)", Values: values("number1", "0", "1", "-1", "9", "-9", "NULL")},
		{ID: "number5", DDL: "NUMBER(5)", Values: values("number5", "0", "32767", "-32768", "99999", "-99999", "NULL")},
		{ID: "number10", DDL: "NUMBER(10)", Values: values("number10", "0", "2147483647", "-2147483648", "9999999999", "-9999999999", "NULL")},
		{ID: "number18", DDL: "NUMBER(18)", Values: values("number18", "0", "9223372036854775807", "-9223372036854775808", "999999999999999999", "NULL")},
		{ID: "number38", DDL: "NUMBER(38)", Values: values("number38", "0", "99999999999999999999999999999999999999", "-99999999999999999999999999999999999999", "NULL")},
		{ID: "number18_5", DDL: "NUMBER(18,5)", Values: values("number18_5", "0", "0.00001", "-0.00001", "1234567890123.45678", "-1234567890123.45678", "NULL")},
		{ID: "number38_10", DDL: "NUMBER(38,10)", Values: values("number38_10", "0", "0.0000000001", "-0.0000000001", "1234567890123456789012345678.0123456789", "NULL")},
		{ID: "varchar2_1", DDL: "VARCHAR2(1)", Values: values("varchar2_1", "'a'", "'Z'", "''", "NULL")},
		{ID: "varchar2_32", DDL: "VARCHAR2(32)", Values: values("varchar2_32", "'abc'", "''", "'中文测试'", "'emoji😀'", "NULL")},
		{ID: "varchar2_4000", DDL: "VARCHAR2(4000)", Values: values("varchar2_4000", "'x'", "RPAD('y', 4000, 'y')", "NULL")},
		{ID: "nvarchar2_32", DDL: "NVARCHAR2(32)", Values: values("nvarchar2_32", "'abc'", "'中文测试'", "'emoji😀'", "''", "NULL")},
		{ID: "char10", DDL: "CHAR(10)", Values: values("char10", "'a         '", "'          '", "'abcdefghij'", "NULL")},
		{ID: "date", DDL: "DATE", Values: values("date", "DATE '1970-01-01'", "DATE '2038-01-19'", "DATE '9999-12-31'", "NULL")},
		{ID: "timestamp6", DDL: "TIMESTAMP(6)", Values: values("timestamp6", "TIMESTAMP '1970-01-01 00:00:00.000000'", "TIMESTAMP '2026-12-31 23:59:59.999999'", "NULL")},
		{ID: "timestamptz6", DDL: "TIMESTAMP(6) WITH TIME ZONE", Values: values("timestamptz6", "TIMESTAMP '2026-01-01 00:00:00 +00:00'", "TIMESTAMP '2026-07-01 12:00:00 +08:00'", "NULL")},
		{ID: "raw16", DDL: "RAW(16)", Values: values("raw16", "HEXTORAW('00')", "HEXTORAW('DEADBEEF')", "NULL")},
		{ID: "raw2000", DDL: "RAW(2000)", Values: values("raw2000", "HEXTORAW('AA')", "NULL")},
		{ID: "clob", DDL: "CLOB", Values: values("clob", "'short'", "TO_CLOB('中文')", "NULL")},
		{ID: "blob", DDL: "BLOB", Values: values("blob", "HEXTORAW('00FF')", "NULL")},
	}
}

// SQLServerMatrix covers integer widths, exact and approximate numerics,
// Unicode and max-length strings, the datetime family and binary identifiers.
func SQLServerMatrix() []MatrixType {
	return []MatrixType{
		{ID: "tinyint", DDL: "tinyint", Values: values("tinyint", "0", "255", "NULL")},
		{ID: "smallint", DDL: "smallint", Values: values("smallint", "0", "32767", "-32768", "NULL")},
		{ID: "int", DDL: "int", Values: values("int", "0", "2147483647", "-2147483648", "NULL")},
		{ID: "bigint", DDL: "bigint", Values: values("bigint", "0", "9223372036854775807", "-9223372036854775808", "NULL")},
		{ID: "bit", DDL: "bit", Values: values("bit", "0", "1", "NULL")},
		{ID: "decimal18_5", DDL: "decimal(18,5)", Values: values("decimal18_5", "0", "0.00001", "-0.00001", "1234567890123.45678", "NULL")},
		{ID: "decimal38_10", DDL: "decimal(38,10)", Values: values("decimal38_10", "0", "0.0000000001", "-0.0000000001", "1234567890123456789012345678.0123456789", "NULL")},
		{ID: "money", DDL: "money", Values: values("money", "0", "922337203685477.5807", "-922337203685477.5808", "NULL")},
		{ID: "float", DDL: "float", Values: values("float", "0", "1.7976931348623157E308", "-1.7976931348623157E308", "NULL")},
		{ID: "char10", DDL: "char(10)", Values: values("char10", "'a'", "'          '", "NULL")},
		{ID: "varchar32", DDL: "varchar(32)", Values: values("varchar32", "'abc'", "''", "'中文测试'", "'emoji😀'", "NULL")},
		{ID: "varchar_max", DDL: "varchar(max)", Values: values("varchar_max", "'short'", "REPLICATE('z', 8000)", "NULL")},
		{ID: "nchar10", DDL: "nchar(10)", Values: values("nchar10", "N'a'", "N'中文'", "NULL")},
		{ID: "nvarchar64", DDL: "nvarchar(64)", Values: values("nvarchar64", "N'abc'", "N'中文测试'", "N'emoji😀'", "N''", "NULL")},
		{ID: "nvarchar_max", DDL: "nvarchar(max)", Values: values("nvarchar_max", "N'short'", "REPLICATE(N'z', 4000)", "NULL")},
		{ID: "date", DDL: "date", Values: values("date", "'0001-01-01'", "'9999-12-31'", "NULL")},
		{ID: "datetime2_7", DDL: "datetime2(7)", Values: values("datetime2_7", "'0001-01-01 00:00:00.0000000'", "'9999-12-31 23:59:59.9999999'", "NULL")},
		{ID: "datetimeoffset_7", DDL: "datetimeoffset(7)", Values: values("datetimeoffset_7", "'2026-01-01 00:00:00 +00:00'", "'2026-07-01 12:00:00 +08:00'", "NULL")},
		{ID: "time_7", DDL: "time(7)", Values: values("time_7", "'00:00:00.0000000'", "'23:59:59.9999999'", "NULL")},
		{ID: "binary16", DDL: "binary(16)", Values: values("binary16", "0x00", "0xDEADBEEF", "NULL")},
		{ID: "varbinary16", DDL: "varbinary(16)", Values: values("varbinary16", "0x00", "0xDEADBEEF", "NULL")},
		{ID: "varbinary_max", DDL: "varbinary(max)", Values: values("varbinary_max", "0x00FF", "NULL")},
		{ID: "uniqueidentifier", DDL: "uniqueidentifier", Values: values("uniqueidentifier", "'00000000-0000-0000-0000-000000000000'", "'DEADBEEF-0000-0000-0000-000000000000'", "NULL")},
	}
}

// PostgresMatrix covers integer widths, exact/approximate numerics, text and
// bytea, the timestamp family, and jsonb/uuid/boolean typed columns.
func PostgresMatrix() []MatrixType {
	return []MatrixType{
		{ID: "smallint", DDL: "smallint", Values: values("smallint", "0", "32767", "-32768", "NULL")},
		{ID: "integer", DDL: "integer", Values: values("integer", "0", "2147483647", "-2147483648", "NULL")},
		{ID: "bigint", DDL: "bigint", Values: values("bigint", "0", "9223372036854775807", "-9223372036854775808", "NULL")},
		{ID: "boolean", DDL: "boolean", Values: values("boolean", "true", "false", "NULL")},
		{ID: "numeric18_5", DDL: "numeric(18,5)", Values: values("numeric18_5", "0", "0.00001", "-0.00001", "1234567890123.45678", "NULL")},
		{ID: "numeric38_10", DDL: "numeric(38,10)", Values: values("numeric38_10", "0", "0.0000000001", "-0.0000000001", "'NaN'", "'Infinity'", "NULL")},
		{ID: "real", DDL: "real", Values: values("real", "0", "3.4028235e38", "-3.4028235e38", "NULL")},
		{ID: "double", DDL: "double precision", Values: values("double", "0", "1.7976931348623157e308", "-1.7976931348623157e308", "'NaN'", "NULL")},
		{ID: "char10", DDL: "char(10)", Values: values("char10", "'a'", "'          '", "NULL")},
		{ID: "varchar32", DDL: "varchar(32)", Values: values("varchar32", "'abc'", "''", "'中文测试'", "'emoji😀'", "NULL")},
		{ID: "text", DDL: "text", Values: values("text", "'short'", "repeat('z', 8000)", "NULL")},
		{ID: "bytea", DDL: "bytea", Values: values("bytea", "'\\x00'::bytea", "'\\xdeadbeef'::bytea", "NULL")},
		{ID: "jsonb", DDL: "jsonb", Values: values("jsonb", "'{}'::jsonb", "'{\"a\":1}'::jsonb", "'[1,2,3]'::jsonb", "NULL")},
		{ID: "uuid", DDL: "uuid", Values: values("uuid", "'00000000-0000-0000-0000-000000000000'", "'deadbeef-0000-0000-0000-000000000000'", "NULL")},
		{ID: "date", DDL: "date", Values: values("date", "'0001-01-01'", "'9999-12-31'", "NULL")},
		{ID: "timestamp6", DDL: "timestamp(6)", Values: values("timestamp6", "'0001-01-01 00:00:00.000000'", "'9999-12-31 23:59:59.999999'", "NULL")},
		{ID: "timestamptz6", DDL: "timestamptz(6)", Values: values("timestamptz6", "'2026-01-01 00:00:00+00'", "'2026-07-01 12:00:00+08'", "NULL")},
		{ID: "time6", DDL: "time(6)", Values: values("time6", "'00:00:00.000000'", "'23:59:59.999999'", "NULL")},
	}
}

// TypeMatrix returns the full catalogue: Oracle, SQL Server and PostgreSQL.
func TypeMatrix() []MatrixSource {
	return []MatrixSource{
		{ID: "oracle", Types: OracleMatrix()},
		{ID: "mssql", Types: SQLServerMatrix()},
		{ID: "postgres", Types: PostgresMatrix()},
	}
}

// MatrixCaseCount counts one case per (type, value) pair across every source.
func MatrixCaseCount() int {
	total := 0
	for _, source := range TypeMatrix() {
		for _, typ := range source.Types {
			total += len(typ.Values)
		}
	}
	return total
}
