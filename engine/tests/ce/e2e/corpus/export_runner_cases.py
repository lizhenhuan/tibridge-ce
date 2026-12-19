#!/usr/bin/env python3
# Copyright 2026 TenSafe, Inc.
"""Export corpus cases into the external-runner JSON contract.

The contract is consumed by ``TestExternalMatrixCases``
(engine/tests/ce/e2e/matrix_external_test.go): one JSON file with a list of
self-contained cases, each carrying source/target DDL, setup and incremental
SQL, a convergence probe and a row-by-row comparison query. Every SQL string may
use ``{schema}``, which the runner replaces with a fresh schema per case.

Only tables that can be expressed cleanly in both the source dialect and TiDB
are exported (lower-case identifiers, no reserved words, mappable column
types). Cases from routes the runner does not wire yet (mssql / oracle sources,
non-TiDB targets) are still written so the pilot ratio can be reviewed; the
runner skips them explicitly.
"""
import argparse
import datetime
import hashlib
import json
import re
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent

DIALECT_SOURCE = {
    "mysql2tidb": "mysql",
    "pg2tidb": "pg",
    "mssql2tidb": "mssql",
    "oracle2tidb": "oracle",
}
RESERVED = {
    "with", "order", "group", "key", "index", "table", "select", "from", "where",
    "values", "default", "primary", "unique", "user", "range", "by", "limit",
    "offset", "set", "check", "constraint", "create", "delete", "insert", "update",
    "references", "join", "on", "as", "and", "or", "not", "null", "like", "in",
    "is", "between", "case", "when", "then", "else", "end", "distinct", "all",
    "each", "rows", "row", "columns", "column", "describe", "explain", "drop",
    "alter", "add", "change", "modify", "rename", "database", "schema", "show",
    "use", "truncate", "replace", "into", "having", "union", "exists", "true",
    "false", "div", "mod", "xor", "regexp", "rlike", "match", "fulltext",
    "spatial", "keys", "partitions", "partition", "system", "rank", "groups",
}
IDENT = re.compile(r"^[a-z_][a-z0-9_]*$")
TYPE_ARGS = re.compile(r"\(([^)]*)\)")

# TiDB identifier/length limits (utf8mb4): VARCHAR max 16383 chars by default.
MAX_VARCHAR = 16383


def map_type(sql_type, family):
    """Return the TiDB column type for a parsed source column, or None."""
    t = " ".join(sql_type.lower().split())
    if not t:
        return None
    unsigned = "unsigned" in t
    # drop dialect noise that does not change the value domain (keep UNSIGNED)
    t = re.sub(r"\b(signed|zerofill)\b", "", t)
    t = re.sub(r"\s+", " ", t).strip()
    m = TYPE_ARGS.search(t)
    args = [a.strip() for a in m.group(1).split(",")] if m else []
    base = t.split("(")[0].strip().strip('[]"`')
    base = re.sub(r"\s+unsigned$", "", base).strip()

    def num(i, default):
        if i >= len(args):
            return default
        match = re.match(r"\d+", args[i])
        return int(match.group(0)) if match else default

    if base in ("enum", "set"):
        return sql_type.strip()
    suffix = " UNSIGNED" if unsigned else ""
    if base in ("tinyint", "bool", "boolean", "bit"):
        if base == "tinyint" and args:
            return f"TINYINT({num(0, 4)}){suffix}"
        if base == "tinyint":
            return f"TINYINT{suffix}"
        return "TINYINT(1)"
    if base == "smallint":
        return f"SMALLINT{suffix}"
    if base == "mediumint":
        return f"MEDIUMINT{suffix}"
    if base == "serial":
        return "BIGINT UNSIGNED"
    if base in ("int", "integer", "int4"):
        return f"INT{suffix}"
    if base == "bigserial":
        return "BIGINT UNSIGNED"
    if base in ("bigint", "int8", "long"):
        return f"BIGINT{suffix}"
    if base in ("decimal", "numeric", "dec", "number", "money", "smallmoney"):
        if base == "money" or base == "smallmoney":
            return "DECIMAL(19,4)"
        if not args:
            # bare NUMBER / NUMERIC: generated literals are integers; DECIMAL(38,0)
            # renders without a fractional part so text matches Oracle/PG
            return "DECIMAL(38,0)"
        p = min(max(num(0, 18), 1), 65)
        scale = min(max(num(1, 0), 0), 30)
        if p - scale > 65:
            p = 65
        return f"DECIMAL({p},{scale})"
    if base in ("float", "real"):
        return "FLOAT"
    if base in ("double", "double precision", "binary_float", "binary_double"):
        return "DOUBLE"
    if base in ("char", "character", "nchar"):
        return f"CHAR({min(max(num(0, 1), 1), 255)})"
    if base in ("varchar", "character varying", "nvarchar", "varchar2", "nvarchar2", "string"):
        if "max" in t:
            return "LONGTEXT"
        length = min(max(num(0, 255), 1), MAX_VARCHAR)
        return f"VARCHAR({length})"
    if base in ("text", "tinytext", "mediumtext", "longtext", "clob", "nclob", "ntext", "citext"):
        return "LONGTEXT"
    if base in ("binary", "varbinary", "raw"):
        if "max" in t:
            return "LONGBLOB"
        return f"VARBINARY({min(max(num(0, 255), 1), 65535)})"
    if base in ("blob", "tinyblob", "mediumblob", "longblob", "bytea", "image", "bfile"):
        return "LONGBLOB"
    if base == "date":
        return "DATE"
    if base in ("time", "time without time zone"):
        if args:
            return f"TIME({min(num(0, 0), 6)})"
        return "TIME"
    if base in ("rowversion",):
        return None
    if base in (
        "datetime", "datetime2", "smalldatetime", "timestamp", "timestamp without time zone",
        "datetimeoffset", "timestamp with time zone", "timestamptz", "timetz", "time with time zone",
    ):
        if args:
            return f"DATETIME({min(num(0, 0), 6)})"
        return "DATETIME"
    if base in ("geometry", "geography"):
        return "LONGTEXT"
    if base in ("json", "jsonb"):
        return "JSON"
    if base in ("uuid", "uniqueidentifier"):
        return "CHAR(36)"
    if base == "sysname":
        return "VARCHAR(128)"
    if base == "xml":
        return "LONGTEXT"
    if family == "string":
        return "VARCHAR(255)"
    if family == "integer":
        return "BIGINT"
    return None


def sql_ident(dialect, name):
    if dialect == "mysql":
        return f"`{name}`"
    if dialect == "pg":
        return f'"{name}"'
    if dialect == "mssql":
        return f"[{name}]"
    if dialect == "oracle":
        # unquoted lower-case folds to upper case in Oracle; the same unquoted
        # spelling resolves on TiDB, so the shared query works on both
        return name
    return f'"{name}"'


STRINGISH = ("char", "varchar", "text", "clob", "string", "enum", "set", "citext", "ntext", "sysname")


def is_stringish(col):
    t = col["sql_type"].lower()
    base = t.split("(")[0].strip().strip('[]"`')
    return col["family"] == "string" or base in STRINGISH


def build_ddl(table, dialect, target, source_dialect=None):
    """CREATE TABLE for the source dialect, or the TiDB target when target=True."""
    cols = []
    for col in table["columns"]:
        name = col["name"]
        if target:
            typ = map_type(col["sql_type"], col["family"])
            if not typ:
                return None
            st = col["sql_type"].lower()
            src_base = st.split("(")[0].strip().strip('[]"`')
            if source_dialect == "mssql":
                if typ == "DATETIME":
                    typ = "DATETIME(3)"
                elif typ == "TIME":
                    typ = "TIME(6)"
                elif src_base == "tinyint":
                    typ = "SMALLINT"
            if source_dialect == "postgres":
                if typ.startswith("DATETIME"):
                    typ = "DATETIME(6)"
                elif typ.startswith("TIME"):
                    typ = "TIME(6)"
                elif src_base in ("geometry", "geography"):
                    typ = "TEXT"
                elif src_base in ("numeric", "decimal", "dec") and not TYPE_ARGS.search(st):
                    typ = "DECIMAL(65,30)"
            if source_dialect == "oracle":
                if src_base in ("int", "integer", "smallint", "int4"):
                    # Oracle INTEGER/INT are NUMBER(38)
                    typ = "DECIMAL(38,0)"
                elif src_base in ("number", "decimal", "numeric", "dec"):
                    ps = _decimal_ps(col["sql_type"])
                    if ps and (ps[1] or 0) == 0:
                        p = max(ps[0] or 18, 1)
                        typ = "BIGINT" if p <= 18 else f"DECIMAL({p},0)"
                elif typ == "DATE" or typ.startswith("DATETIME"):
                    # Oracle DATE always carries a time component
                    typ = "DATETIME(6)"
                elif src_base == "float":
                    # Oracle FLOAT is in the NUMBER family (unbounded scale)
                    typ = "DECIMAL(65,30)"
                elif src_base in ("binary_float", "binary_double"):
                    typ = "DOUBLE"
            col_base = col["sql_type"].lower().split("(")[0].strip().strip('[]"`')
            if is_stringish(col) and col_base not in ("enum", "set") and typ.upper().split("(")[0] not in ("JSON",):
                typ = typ + " COLLATE utf8mb4_bin"
        else:
            typ = col["sql_type"].strip()
            if not typ:
                return None
            if dialect == "postgres":
                cbase = col["sql_type"].lower().split("(")[0].strip().strip('[]"`')
                if cbase in ("geometry", "geography"):
                    typ = "TEXT"
            if dialect == "mysql":
                typ = re.sub(r"\bAUTO_INCREMENT\b", "", typ, flags=re.I).strip()
                if typ.upper() == "SERIAL":
                    typ = "BIGINT UNSIGNED"
                col_base = col["sql_type"].lower().split("(")[0].strip().strip('[]"`')
                if is_stringish(col) and col_base not in ("enum", "set"):
                    typ = typ + " COLLATE utf8mb4_bin"
            if dialect == "oracle":
                col_base = col["sql_type"].lower().split("(")[0].strip().strip('[]"`')
                if col_base == "number":
                    args = TYPE_ARGS.search(col["sql_type"])
                    if not args:
                        # bare NUMBER is treated as scale 30 by the applier; pin
                        # it to the same scale as the DECIMAL(38,0) target
                        typ = "NUMBER(38,0)"
                    elif "," not in args.group(1):
                        # NUMBER(p) means scale 0
                        m = re.match(r"\s*(\d+)", args.group(1))
                        if m:
                            typ = f"NUMBER({m.group(1)},0)"
            if dialect == "pg":
                typ = re.sub(r"\b(serial|bigserial)\b", "integer", typ, flags=re.I).strip()
        null = "" if col["nullable"] else " NOT NULL"
        cols.append(f"  {sql_ident(dialect, name)} {typ}{null}")
    pk = table["primary_key"]
    if pk:
        cols.append("  PRIMARY KEY (" + ", ".join(sql_ident(dialect, c) for c in pk) + ")")
    tbl = table["table"]
    q = "{schema}." + sql_ident(dialect, tbl)
    suffix = ""
    if (target and source_dialect == "mysql") or (not target and dialect == "mysql"):
        suffix = " DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin"
    return f"CREATE TABLE {q} (\n" + ",\n".join(cols) + "\n)" + suffix


def _decimal_ps(sql_type):
    m = TYPE_ARGS.search(sql_type.lower())
    if not m:
        return None
    parts = [x.strip() for x in m.group(1).split(",")]

    def num(i, default):
        if i < len(parts):
            mm = re.match(r"\d+", parts[i])
            if mm:
                return int(mm.group(0))
        return default

    return num(0, 18), num(1, 0)


def _target_fsp(sql_type, family, dialect):
    """Fractional digits of the TiDB target column for this source type."""
    if dialect == "mssql":
        t = sql_type.lower()
        if "datetime2" in t:
            return 6
        if "datetime" in t:
            return 3
        if t.startswith("time"):
            return 3
        return 0
    typ = map_type(sql_type, family) or ""
    if typ.upper().startswith(("DATETIME", "TIME")):
        m = TYPE_ARGS.search(typ)
        if m:
            return min(int(m.group(1).split(",")[0]), 6)
    return 0


def _decimal_literal(profile, p, s):
    p = max(p or 18, 1)
    s = max(min(s or 0, 30), 0)
    int_digits = max(p - s, 0)
    max_val = ("9" * min(int_digits, 65)) if int_digits else "0"
    if s > 0:
        max_val = max_val + "." + "9" * s
        tiny = "0." + "0" * (s - 1) + "1"
    else:
        tiny = "1"
    if profile == "zero":
        return "0"
    if profile == "max":
        return max_val
    if profile == "min":
        return "-" + max_val
    if profile == "negative":
        return "-" + (tiny if int_digits == 0 else "1")
    if profile in ("scale_max", "tiny"):
        return tiny
    if profile == "scale_round":
        if s == 0:
            return "2"
        head = "1" if int_digits >= 1 else "0"
        return head + "." + "2" * s
    return None


def _decimal_default(row, p, s):
    p = max(p or 18, 1)
    s = max(min(s or 0, 30), 0)
    int_digits = max(p - s, 0)
    top = 10 ** min(int_digits, 18) if int_digits > 0 else 1
    iv = row % top if int_digits > 0 else 0
    if s == 0:
        return str(iv)
    frac = "5" if s == 1 else "25" + "0" * (s - 2)
    return f"{iv}.{frac}"


def literal(family, sql_type, dialect, row, profile=None):
    """A deterministic, type-appropriate SQL literal for one cell.

    Profile values are adapted to the declared type (precision/scale, fsp,
    width, charset) so a boundary value is never silently rounded/truncated
    differently from the probe that checks it.
    """
    if profile == "null":
        return "NULL"
    t = sql_type.lower()
    unsigned = "unsigned" in t
    base_t = t.split("(")[0].strip().strip('[]"`')
    if dialect == "mssql" and base_t == "tinyint":
        unsigned = True
    if dialect == "mysql" and base_t == "serial":
        unsigned = True
    if base_t in ("geometry", "geography"):
        if profile == "null":
            return "NULL"
        return str_literal(str(row), "varchar(64)", dialect)
    if profile in ("true", "false"):
        if dialect == "postgres":
            return "TRUE" if profile == "true" else "FALSE"
        return "1" if profile == "true" else "0"
    if base_t in ("enum", "set"):
        member = re.search(r"'((?:[^']|'')*)'", sql_type)
        return "'" + (member.group(1) if member else "v") + "'"
    bare_numeric = base_t in ("decimal", "numeric", "dec", "number") and not TYPE_ARGS.search(t)
    if bare_numeric:
        if profile in ("zero", "scale_max", "tiny"):
            return "0"
        if profile == "scale_round":
            return "1"
        if profile == "min":
            return "-1"
        if profile == "max":
            return "99999"
        if profile == "negative":
            return str(-row)
        return str(row)
    if base_t in ("decimal", "numeric", "dec", "number"):
        ps = _decimal_ps(sql_type)
        if ps and profile is not None:
            val = _decimal_literal(profile, ps[0], ps[1])
            if val is not None:
                return val
    if base_t in ("money", "smallmoney"):
        if base_t == "money":
            hi, lo, large = "922337203685477.5807", "-922337203685477.5808", "100000.0000"
        else:
            hi, lo, large = "214748.3647", "-214748.3648", "10000.0000"
        if profile in ("zero",):
            return "0"
        if profile in ("tiny", "scale_max"):
            return "0.0001"
        if profile == "scale_round":
            return "1.2345"
        if profile == "max":
            return hi
        if profile == "min":
            return lo
        if profile == "negative":
            return "-1"
        if profile == "large":
            return large
        if profile == "null":
            return "NULL"
        return f"{row}.2500"
    if "uniqueidentifier" in t or re.search(r"\buuid\b", t):
        if profile == "empty":
            return "'00000000-0000-0000-0000-000000000000'"
        return "'00000000-0000-0000-0000-000000000001'"
    if base_t == "year":
        if profile == "zero":
            return "0"
        if profile == "min":
            return "1901"
        if profile == "max":
            return "2155"
        if profile == "negative":
            return "2000"
        return "2024"
    if profile == "zero":
        return "0"
    if profile == "min":
        if unsigned:
            return "0"
        if "tinyint" in t:
            return "-128"
        if "smallint" in t:
            return "-32768"
        if "bigint" in t:
            return "-9223372036854775807"
        return "-2147483648"
    if profile == "max":
        if unsigned:
            if "bigint" in t or "serial" in t:
                return "18446744073709551615"
            if "mediumint" in t:
                return "16777215"
            if "smallint" in t:
                return "65535"
            if "tinyint" in t:
                return "255"
            if "int" in t or "integer" in t:
                return "4294967295"
        if "tinyint" in t:
            return "127"
        if "smallint" in t:
            return "32767"
        if "bigint" in t or "serial" in t:
            return "9223372036854775807"
        return "2147483647"
    if profile == "negative":
        return "0" if unsigned else str(-row)
    if profile == "tiny":
        # dyadic value: exact in both float32 and decimal literals, so the
        # SQL equality probe holds for FLOAT columns
        return "0.0009765625"
    if profile == "large":
        return "1048576"
    if profile == "scale_max":
        return "0.00001"
    if profile == "scale_round":
        return "1.23456"
    if profile == "bytes":
        if family == "binary":
            if base_t == "binary":
                m = TYPE_ARGS.search(t)
                n = 2
                if m and m.group(1).strip().isdigit():
                    n = max(1, min(int(m.group(1).strip()), 255))
                return binary_literal(dialect, "ab" * n)
            return binary_literal(dialect, "00ff")
        return "0"
    if profile == "empty":
        if family == "string":
            return "''"
        if family == "binary":
            return binary_literal(dialect, "")
        if family == "special":
            return "'{}'"
        return "0"
    if profile == "ascii":
        return str_literal("abcdef", sql_type, dialect)
    if profile in ("unicode_cjk", "emoji"):
        text = "中文测试" if profile == "unicode_cjk" else "emoji😀"
        return str_literal(text, sql_type, dialect)
    if profile == "long":
        m = TYPE_ARGS.search(t)
        n = 64
        if m:
            mm = re.match(r"\s*(\d+)", m.group(1).split(",")[0])
            if mm:
                n = max(1, min(int(mm.group(1)), 64))
        return str_literal("x" * n, sql_type, dialect)
    if base_t == "date" or (t.startswith("date") and "time" not in t):
        if profile == "epoch":
            return "'1970-01-01'"
        if profile == "far_future":
            return "'2038-01-19'"
        if profile == "fractional_second":
            return "'2026-01-02'"
    if base_t == "time" or (t.startswith("time") and "stamp" not in t and "datetime" not in t):
        fsp = _target_fsp(sql_type, family, dialect)
        if profile == "epoch":
            return "'00:00:00'"
        if profile == "far_future":
            return "'23:59:59'"
        if profile == "fractional_second":
            if fsp > 0:
                return "'03:04:05." + "123456"[:fsp] + "'"
            return "'03:04:06'"
    if profile == "epoch":
        if dialect == "mysql" and base_t == "timestamp":
            return "'1970-01-01 00:00:01'"
        return "'1970-01-01 00:00:00'"
    if profile == "far_future":
        return "'2038-01-19 03:14:07'"
    if profile == "fractional_second":
        if dialect == "mssql":
            if base_t == "smalldatetime":
                return "'2026-01-02 03:04:00'"
            if base_t == "datetime":
                return "'2026-01-02 03:04:05.123'"
            if base_t == "datetime2":
                return "'2026-01-02 03:04:05.123456'"
        fsp = _target_fsp(sql_type, family, dialect)
        if fsp > 0:
            return "'2026-01-02 03:04:05." + "123456"[:fsp] + "'"
        return "'2026-01-02 03:04:06'"
    if profile == "sample":
        if "json" in t:
            return "'{\"a\": 1}'"
        if "uuid" in t or "uniqueidentifier" in t:
            return "'00000000-0000-0000-0000-000000000001'"
        return str_literal("sample", sql_type, dialect)
    if family == "integer":
        return str(row)
    if family == "decimal":
        ps = _decimal_ps(sql_type)
        if ps:
            return _decimal_default(row, ps[0], ps[1])
        return f"{row}.25"
    if family == "float":
        return f"{row}.5"
    if family == "temporal":
        day = (datetime.date(2024, 1, 1) + datetime.timedelta(days=max(row - 1, 0))).isoformat()
        if base_t == "date" or (t.startswith("date") and "time" not in t):
            return f"'{day}'"
        if base_t == "time" or (t.startswith("time") and "stamp" not in t and "datetime" not in t):
            return f"'10:00:{row % 60:02d}'"
        return f"'{day} 10:00:{row % 60:02d}'"
    if family == "boolean":
        if dialect == "postgres":
            return "TRUE" if row % 2 else "FALSE"
        return str(row % 2)
    if family == "binary":
        return binary_literal(dialect, "00ff")
    if family == "special":
        if "json" in t:
            return "'{\"a\": 1}'"
        return "'00000000-0000-0000-0000-000000000001'"
    return str_literal(f"v{row}", sql_type, dialect)


def str_literal(text, sql_type, dialect):
    """Quote and fit a string literal; T-SQL needs N'...' for non-ASCII."""
    t = sql_type.lower()
    if dialect == "mssql" and "nvarchar" not in t and "nchar" not in t and any(ord(c) > 127 for c in text):
        text = "abcd"
    fitted = fit_string(text, sql_type, dialect)
    lit = "'" + fitted.replace("'", "''") + "'"
    if dialect == "mssql" and any(ord(c) > 127 for c in fitted):
        lit = "N" + lit
    return lit


def _utf16_len(text):
    return sum(2 if ord(ch) > 0xFFFF else 1 for ch in text)


def fit_string(text, sql_type, dialect=None):
    """Truncate a string literal to the declared CHAR/VARCHAR length.

    T-SQL NCHAR/NVARCHAR count UTF-16 code units (an emoji is 2); Oracle
    CHAR/VARCHAR2 without CHAR count bytes; everything else counts characters.
    """
    t = sql_type.lower()
    if "char" not in t and "varchar" not in t:
        return text
    m = TYPE_ARGS.search(t)
    if not m:
        base = t.split("(")[0].strip()
        limit = 1 if base in ("char", "character", "nchar") else 0
        return text[:limit] if limit and len(text) > limit else text
    mm = re.match(r"\s*(\d+)", m.group(1).split(",")[0])
    if not mm:
        return text
    limit = int(mm.group(1))
    if limit <= 0:
        return text
    if dialect == "mssql" and ("nvarchar" in t or "nchar" in t):
        out = ""
        for ch in text:
            if _utf16_len(out + ch) > limit:
                break
            out += ch
        return out
    if dialect == "oracle" and "char" in t:
        args_part = t[t.find("("):]
        unicode_semantics = "nvarchar2" in t or "nchar" in t or "char" in args_part.replace("varchar2", "").replace("char(", "")
        if "char" not in args_part:
            out = ""
            for ch in text:
                if len((out + ch).encode("utf-8")) > limit:
                    break
                out += ch
            if out == "" and text:
                return "a"[:limit]
            return out
    if len(text) > limit:
        return text[:limit]
    return text


def binary_literal(dialect, hexstr):
    if dialect == "mysql":
        return "X'" + hexstr + "'"
    if dialect in ("pg", "postgres"):
        return "'\\x" + hexstr + "'"
    if dialect == "mssql":
        return "0x" + (hexstr or "00")
    if dialect == "oracle":
        return "HEXTORAW('" + hexstr + "')"
    return "X'" + hexstr + "'"


def string_pk_token(row, sql_type):
    """Short unique token that fits the declared CHAR/VARCHAR width."""
    m = TYPE_ARGS.search(sql_type.lower())
    limit = None
    if m:
        head = m.group(1).split(",")[0].strip()
        if head.isdigit():
            limit = int(head)
    token = str(row)
    if limit is None or len(token) <= limit:
        return token
    if limit == 1:
        return "0123456789abcdefghijklmnopqrstuvwxyz"[row % 36]
    return token[:limit]


def row_values(table, dialect, row, overrides=None, null_row=None):
    """One INSERT for a generated row; skips nothing (all columns listed)."""
    cols, vals = [], []
    pk = set(table["primary_key"])
    for col in table["columns"]:
        name = col["name"]
        if overrides and name in overrides:
            val = overrides[name]
        elif col["name"] in pk and col["family"] in ("integer", "decimal", "float", "string", "binary"):
            if col["family"] == "string":
                val = "'" + string_pk_token(row, col["sql_type"]) + "'"
            elif col["family"] == "binary":
                val = binary_literal(dialect, f"{row:02x}")
            else:
                val = str(row)
        elif null_row and row == null_row and col["nullable"] and name not in pk:
            val = "NULL"
        else:
            val = literal(col["family"], col["sql_type"], dialect, row)
        if dialect == "oracle" and col["family"] == "temporal" and val.startswith("'"):
            obase = col["sql_type"].lower().split("(")[0].strip()
            if obase == "date":
                val = "DATE " + val
            elif obase.startswith("timestamp") or obase in ("datetime",):
                val = "TIMESTAMP " + val
        cols.append(sql_ident(dialect, name))
        vals.append(val)
    return f"INSERT INTO {{schema}}.{sql_ident(dialect, table['table'])} (" + ", ".join(cols) + ") VALUES (" + ", ".join(vals) + ")"


def row_tuple(table, dialect, row, null_row=None):
    """Return "(v1, v2, ...)" for one generated row."""
    single = row_values(table, dialect, row, null_row=null_row)
    start = single.index("VALUES (") + len("VALUES ")
    return single[start:]


def batched_inserts(table, dialect, total_rows, batch=64):
    """Insert rows 1..total_rows with multi-row INSERT statements."""
    cols = ", ".join(sql_ident(dialect, c["name"]) for c in table["columns"])
    head = f"INSERT INTO {{schema}}.{sql_ident(dialect, table['table'])} ({cols}) VALUES "
    stmts = []
    for start in range(1, total_rows + 1, batch):
        end = min(start + batch - 1, total_rows)
        tuples = ", ".join(row_tuple(table, dialect, r) for r in range(start, end + 1))
        stmts.append(head + tuples)
    return stmts


def materialize(table, dialect, rows=5):
    stmts = []
    for r in range(1, rows + 1):
        stmts.append(row_values(table, dialect, r, null_row=rows if rows >= 4 else None))
    return stmts


def has_mssql_rowversion(table):
    if table["dialect"] != "mssql":
        return False
    for col in table["columns"]:
        base = col["sql_type"].lower().split("(")[0].strip().strip('[]"`')
        if base in ("timestamp", "rowversion"):
            return True
    return False


def has_enum_set(table):
    for col in table["columns"]:
        base = col["sql_type"].lower().split("(")[0].strip().strip('[]"`')
        if base in ("enum", "set"):
            return True
    return False


def eligible(table):
    if table["dialect"] not in ("mysql", "postgres"):
        return False
    if has_spatial(table):
        return False
    if not table["primary_key"]:
        return False
    if not IDENT.match(table["table"]) or table["table"] in RESERVED:
        return False
    if has_mssql_rowversion(table) or has_enum_set(table):
        return False
    for col in table["columns"]:
        if not IDENT.match(col["name"]) or col["name"] in RESERVED:
            return False
        if not map_type(col["sql_type"], col["family"]):
            return False
    pk = set(table["primary_key"])
    if not any(c["name"] in pk for c in table["columns"]):
        return False
    return True


def lowercase_table(table):
    """External dialects (T-SQL / Oracle) use mixed-case names in the corpus; fold
    them to lower case so the shared comparison query stays valid on both the
    source and TiDB once those fixtures are wired."""
    renamed = {}
    for col in table["columns"]:
        renamed[col["name"]] = col["name"].lower()
    copy = dict(table)
    copy["table"] = table["table"].lower()
    copy["columns"] = [dict(c, name=c["name"].lower()) for c in table["columns"]]
    copy["primary_key"] = [renamed.get(p, p.lower()) for p in table["primary_key"]]
    copy["unique_keys"] = [[renamed.get(c, c.lower()) for c in k] for k in table["unique_keys"]]
    copy["indexes"] = [[renamed.get(c, c.lower()) for c in k] for k in table["indexes"]]
    return copy


def eligible_external(table):
    """mssql / oracle tables can be exported for the pilot ratio but are skipped by the runner."""
    if table["dialect"] not in ("mssql", "oracle"):
        return False
    if not table["primary_key"]:
        return False
    if not IDENT.match(table["table"]) or table["table"] in RESERVED:
        return False
    if has_mssql_rowversion(table) or has_enum_set(table) or has_mssql_xml(table) or has_oracle_interval(table) or has_spatial(table):
        return False
    for col in table["columns"]:
        if not IDENT.match(col["name"]) or col["name"] in RESERVED:
            return False
        if not map_type(col["sql_type"], col["family"]):
            return False
    return True


FLOW_OPS = {
    "insert_only": ["insert"],
    "insert_delete": ["insert", "delete"],
    "update_delete": ["update", "delete"],
    "update_all_rows": ["update"],
    "snapshot_bulk_insert": ["insert"],
    "snapshot_insert_update_delete": ["insert", "update", "delete"],
    "update_only": ["update"],
    "delete_half": ["delete"],
    "insert_two": ["insert_two"],
    "insert_three": ["insert_three"],
    "update_two": ["update_two"],
    "null_roundtrip": ["null_update"],
}


MSSQL_QUERY_MODE = "convert"


def _base(col):
    return col["sql_type"].lower().split("(")[0].strip().strip('[]"`')


def _is_datetime_col(col):
    st = col["sql_type"].lower()
    return any(k in st for k in ("datetime", "timestamp", "smalldatetime"))


def _is_uuid_col(col):
    st = col["sql_type"].lower()
    return "uniqueidentifier" in st or bool(re.search(r"\buuid\b", st))


def _is_time_only_col(col):
    st = col["sql_type"].lower()
    base = _base(col)
    return base == "time" or base.startswith("time ")


def _mssql_awkward(col):
    return _is_datetime_col(col) or _is_uuid_col(col) or _is_time_only_col(col)


def has_spatial(table):
    for col in table["columns"]:
        base = col["sql_type"].lower().split("(")[0].strip().strip('[]"`')
        if base in ("geometry", "geography"):
            return True
    return False


def has_oracle_interval(table):
    if table["dialect"] != "oracle":
        return False
    for col in table["columns"]:
        if "interval" in col["sql_type"].lower():
            return True
    return False


def has_mssql_xml(table):
    if table["dialect"] != "mssql":
        return False
    for col in table["columns"]:
        if _base(col) == "xml":
            return True
    return False


def mssql_convert_expr(col):
    """T-SQL source-side expression that renders the value like TiDB does."""
    name = f"[{col['name']}]"
    if _is_uuid_col(col):
        return f"CONVERT(char(36), {name}) AS {name}"
    if _is_datetime_col(col):
        return f"CONVERT(varchar(23), {name}, 121) AS {name}"
    return name


def _mssql_col_expr(col, mode):
    name = f"[{col['name']}]"
    if _base(col) in ("char", "nchar"):
        return f"RTRIM({name}) AS {name}"
    if mode == "convert" and _is_datetime_col(col) or mode == "convert" and _is_uuid_col(col):
        return mssql_convert_expr(col)
    if mode == "exclude" and False:
        pass
    if _base(col) == "bit":
        # go-mssqldb renders bit as true/false while TiDB TINYINT(1) renders 0/1
        if mode == "convert":
            return f"CONVERT(int, {name}) AS {name}"
        return name
    if _base(col) == "date" and mode == "convert":
        # go-mssqldb renders DATE as a time.Time string; compare ISO date text
        return f"CONVERT(char(10), {name}, 23) AS {name}"
    return name


def build_queries(table):
    """Return (query, source_query_or_None, n_columns); both select the same columns."""
    dialect = table["dialect"]
    tbl = "{schema}." + table["table"]
    pk_order = ", ".join(table["primary_key"])
    if dialect == "mssql":
        cols = table["columns"]
        if MSSQL_QUERY_MODE != "convert":
            kept = [c for c in cols if not _mssql_awkward(c)]
            if not kept:
                kept = [c for c in cols if c["name"] == table["primary_key"][0]]
        else:
            kept = [c for c in cols if not _is_time_only_col(c)]
            if not kept:
                kept = [c for c in cols if c["name"] == table["primary_key"][0]]
        target_exprs = [_mssql_col_expr(c, "exclude") for c in kept]
        query = f"SELECT {', '.join(target_exprs)} FROM {{schema}}.[{table['table']}] ORDER BY {', '.join('[' + p + ']' for p in table['primary_key'])}"
        source_query = None
        if MSSQL_QUERY_MODE == "convert":
            src_exprs = [_mssql_col_expr(c, "convert") for c in kept]
            source_query = f"SELECT {', '.join(src_exprs)} FROM {{schema}}.[{table['table']}] ORDER BY {', '.join('[' + p + ']' for p in table['primary_key'])}"
        return query, source_query, len(kept)
    if dialect == "postgres":
        # unquoted lower-case identifiers are valid in both PostgreSQL and TiDB
        names = [c["name"] for c in table["columns"]]
        query = f"SELECT {', '.join(names)} FROM {tbl} ORDER BY {pk_order}"
        def pg_src_expr(c):
            base = _base(c)
            name = c["name"]
            if c["family"] == "boolean" or base in ("bool", "boolean"):
                return f"CAST({name} AS int) AS {name}"
            if base.startswith("timestamp") or base in ("timestamptz",):
                return f"to_char({name}, 'YYYY-MM-DD HH24:MI:SS.US') AS {name}"
            if base == "time" or base.startswith("time "):
                return f"to_char({name}, 'HH24:MI:SS.US') AS {name}"
            if base in ("char", "character", "bpchar"):
                return f"rtrim({name}) AS {name}"
            if base == "date":
                return f"to_char({name}, 'YYYY-MM-DD') AS {name}"
            if base in ("numeric", "decimal", "dec") and not TYPE_ARGS.search(c["sql_type"].lower()):
                return f"CAST(CAST({name} AS NUMERIC(65,30)) AS text) AS {name}"
            return name
        exprs = [pg_src_expr(c) for c in table["columns"]]
        source_query = None
        if any(e != c["name"] for e, c in zip(exprs, table["columns"])):
            source_query = f"SELECT {', '.join(exprs)} FROM {tbl} ORDER BY {pk_order}"
        return query, source_query, len(names)
    def column_expr(c):
        name = sql_ident(dialect, c["name"])
        if dialect == "mysql" and c["family"] == "float":
            # MySQL's text protocol prints FLOAT with six significant digits
            # ("1.04858e+06") while TiDB prints the shortest round-trip form
            # ("1.048576e+06") even though the stored value is identical. Read
            # a fixed-point DECIMAL(30,10) literal that holds every generated
            # float boundary exactly, so both servers emit the same text.
            return f"CAST({name} AS DECIMAL(30,10)) AS {name}"
        return name

    exprs = [column_expr(c) for c in table["columns"]]
    query = f"SELECT {', '.join(exprs)} FROM {tbl} ORDER BY {', '.join(sql_ident(dialect, p) for p in table['primary_key'])}"
    source_query = None
    if dialect == "oracle":
        def ora_expr(c):
            base = _base(c)
            name = c["name"]
            if base == "date" or base.startswith("timestamp") or base in ("timestamptz",):
                return f"to_char({name}, 'YYYY-MM-DD HH24:MI:SS.FF6') AS {name}"
            return name
        oexprs = [ora_expr(c) for c in table["columns"]]
        if any(e != c["name"] for e, c in zip(oexprs, table["columns"])):
            source_query = f"SELECT {', '.join(oexprs)} FROM {tbl} ORDER BY {pk_order}"
    return query, source_query, len(exprs)


def oracle_terminate(case):
    """Oracle runner feeds statements to sqlplus, which silently skips a
    statement that does not end with a semicolon."""
    if case.get("source") != "oracle":
        return case

    def term(stmt):
        stmt = stmt.rstrip()
        return stmt if stmt.endswith(";") else stmt + ";"

    case["source_ddl"] = term(case["source_ddl"])
    case["setup_sql"] = [term(x) for x in case["setup_sql"]]
    case["incremental_sql"] = [term(x) for x in case["incremental_sql"]]
    for ddl in case.get("ddl_after_snapshot", []) or []:
        if ddl.get("source"):
            ddl["source"] = term(ddl["source"])
    return case


def export_table_cases(table, route_id, source):
    dialect = table["dialect"]
    table_id = f"{table['source_id']}.{table['table']}"
    table_q = "{schema}." + sql_ident(dialect, table["table"])
    tq = f"{{schema}}.`{table['table']}`"  # probe table ref: always TiDB backticks
    pk = table["primary_key"]
    pk0 = pk[0]
    pk_col = next(c for c in table["columns"] if c["name"] == pk0)

    def _oracle_temporal_wrap(obase, val):
        if obase == "date":
            return "DATE " + val
        if obase.startswith("timestamp") or obase == "datetime":
            return "TIMESTAMP " + val
        return val

    def pk_value(row):
        if pk_col["family"] in ("integer", "decimal", "float"):
            return str(row)
        if pk_col["family"] == "binary":
            return binary_literal(dialect, f"{row:02x}")
        if pk_col["family"] == "temporal":
            val = literal("temporal", pk_col["sql_type"], dialect, row)
            if dialect == "oracle":
                obase = pk_col["sql_type"].lower().split("(")[0].strip()
                return _oracle_temporal_wrap(obase, val)
            return val
        return "'" + string_pk_token(row, pk_col["sql_type"]) + "'"

    def pk_probe_value(row):
        if pk_col["family"] == "binary":
            return f"X'{row:02x}'"
        if pk_col["family"] == "temporal":
            v = literal("temporal", pk_col["sql_type"], "mysql", row)
            inner = v[1:-1]
            base = pk_col["sql_type"].lower().split("(")[0].strip()
            if " " not in inner:
                if dialect == "oracle":
                    # Oracle DATE targets DATETIME(6); probe uses datetime text
                    inner += " 00:00:00.000000"
            elif "." not in inner:
                fsp = _target_fsp(pk_col["sql_type"], "temporal", dialect)
                if dialect in ("oracle", "postgres") and base.startswith("timestamp"):
                    fsp = 6
                if fsp > 0:
                    inner += "." + "0" * fsp
            return "'" + inner + "'"
        return pk_value(row)

    rows = 5
    query, source_query, ncols = build_queries(table)
    target_ddl = build_ddl(table, "mysql", target=True, source_dialect=dialect)
    source_ddl = build_ddl(table, dialect, target=False)
    if not source_ddl or not target_ddl:
        return []

    base_inserts = materialize(table, dialect, rows)
    non_pk_cols = [c for c in table["columns"] if c["name"] not in pk]
    update_col = None
    for candidate in non_pk_cols:
        if candidate["family"] in ("integer", "decimal", "float"):
            update_col = candidate
            break

    def pick_update(literal_row):
        col = update_col or next((c for c in non_pk_cols if c["family"] == "string"), None)
        if col is None:
            return None
        return col, literal(col["family"], col["sql_type"], dialect, literal_row)

    def pk_cond(row):
        return f"`{pk0}` = {pk_probe_value(row)}"

    def val_cond(col_name, val):
        if val == "NULL":
            return f"`{col_name}` IS NULL"
        return f"`{col_name}` = {val}"

    out = []

    def emit(case):
        if source_query:
            case["source_query"] = source_query
        out.append(oracle_terminate(case))

    def make_case(kind, suffix, ops, extra_overrides=None):
        setup = list(base_inserts)
        inc = []
        if kind == "schema":
            inc.append(row_values(table, dialect, rows + 1))
            probe = f"SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)}"
            expect = "1"
        elif kind == "value":
            col = extra_overrides["column"]
            prof = extra_overrides["profile"]
            if prof == "null" and not col["nullable"]:
                return
            if col["name"] in pk and prof in ("null", "empty"):
                return
            if dialect == "oracle" and prof == "empty":
                # Oracle treats '' as NULL
                if not col["nullable"] or col["name"] in pk:
                    return
                val = "NULL"
            else:
                val = literal(col["family"], col["sql_type"], dialect, 1, profile=prof)
            if col["name"] == pk0:
                # a PK boundary value must not collide with another generated row's key
                taken = {pk_value(r) for r in range(2, rows + 2)}
                if val in taken:
                    try:
                        shifted = str(int(float(val)) + 10)
                    except ValueError:
                        return
                    if shifted in taken or shifted == pk_value(1):
                        return
                    val = shifted
            probe_val = val[1:] if val.startswith("N'") else val
            if dialect == "oracle" and col["family"] == "binary":
                if val.startswith("HEXTORAW('") and val.endswith("')"):
                    probe_val = "X'" + val[len("HEXTORAW('"):-2] + "'"
            if dialect == "postgres" and col["family"] == "binary":
                # pg bytea literal '\x00ff' is not valid TiDB hex; probe uses X'00ff'
                if len(val) >= 3 and val[0] == "'" and val[1] == chr(92) and val[2] == "x" and val.endswith("'"):
                    probe_val = "X'" + val[3:-1] + "'"
            setup[0] = row_values(table, dialect, 1, overrides={col["name"]: val})
            inc.append(row_values(table, dialect, rows + 1))
            if col["name"] == pk0:
                probe = (f"SELECT (SELECT COUNT(*) FROM {tq} WHERE `{pk0}` = {probe_val}) + "
                         f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)})")
            else:
                probe = (f"SELECT (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(1)} AND {val_cond(col['name'], probe_val)}) + "
                         f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)})")
            expect = "2"
        else:
            opset = set(ops)
            if opset == {"insert_two"}:
                inc.append(row_values(table, dialect, rows + 1))
                inc.append(row_values(table, dialect, rows + 2))
                probe = (f"SELECT (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)}) + "
                         f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 2)})")
                expect = "2"
            elif opset == {"update_two"}:
                upd1 = pick_update(rows + 7)
                col = update_col or next((c for c in non_pk_cols if c["family"] == "string"), None)
                if upd1 is None or col is None:
                    return
                col, newval1 = upd1
                newval2 = literal(col["family"], col["sql_type"], dialect, rows + 8)
                inc.append(f"UPDATE {table_q} SET {sql_ident(dialect, col['name'])} = {newval1} WHERE {sql_ident(dialect, pk0)} = {pk_value(1)}")
                inc.append(f"UPDATE {table_q} SET {sql_ident(dialect, col['name'])} = {newval2} WHERE {sql_ident(dialect, pk0)} = {pk_value(2)}")
                probe = (f"SELECT (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(1)} AND {val_cond(col['name'], newval1)}) + "
                         f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(2)} AND {val_cond(col['name'], newval2)})")
                expect = "2"
            elif opset == {"insert_three"}:
                inc.append(row_values(table, dialect, rows + 1))
                inc.append(row_values(table, dialect, rows + 2))
                inc.append(row_values(table, dialect, rows + 3))
                probe = (f"SELECT (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)}) + "
                         f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 2)}) + "
                         f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 3)})")
                expect = "3"
            elif "null_update" in opset:
                nullable = [c for c in non_pk_cols if c["nullable"]]
                if not nullable:
                    return
                col = nullable[0]
                inc.append(f"UPDATE {table_q} SET {sql_ident(dialect, col['name'])} = NULL WHERE {sql_ident(dialect, pk0)} = {pk_value(1)}")
                probe = f"SELECT COUNT(*) FROM {tq} WHERE {pk_cond(1)} AND `{col['name']}` IS NULL"
                expect = "1"
            elif opset == {"insert"} or opset == {"insert", "update"} and "delete" not in opset and len(opset) == 1:
                inc.append(row_values(table, dialect, rows + 1))
                probe = f"SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)}"
                expect = "1"
            elif opset == {"update"} or (opset == {"insert", "update"} and "delete" not in opset):
                upd = pick_update(rows + 7)
                if upd is None:
                    return
                col, newval = upd
                inc.append(f"UPDATE {table_q} SET {sql_ident(dialect, col['name'])} = {newval} WHERE {sql_ident(dialect, pk0)} = {pk_value(1)}")
                if "insert" in opset:
                    inc.insert(0, row_values(table, dialect, rows + 1))
                probe = f"SELECT COUNT(*) FROM {tq} WHERE {pk_cond(1)} AND {val_cond(col['name'], newval)}"
                expect = "1"
            elif opset == {"delete"}:
                inc.append(f"DELETE FROM {table_q} WHERE {sql_ident(dialect, pk0)} = {pk_value(rows)}")
                probe = f"SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows)}"
                expect = "0"
            elif opset == {"insert", "delete"}:
                inc.append(row_values(table, dialect, rows + 1))
                inc.append(f"DELETE FROM {table_q} WHERE {sql_ident(dialect, pk0)} = {pk_value(rows)}")
                probe = (f"SELECT (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)}) + "
                         f"(1 - (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows)}))")
                expect = "2"
            elif opset == {"update", "delete"}:
                upd = pick_update(rows + 7)
                if upd is None:
                    return
                col, newval = upd
                inc.append(f"UPDATE {table_q} SET {sql_ident(dialect, col['name'])} = {newval} WHERE {sql_ident(dialect, pk0)} = {pk_value(1)}")
                inc.append(f"DELETE FROM {table_q} WHERE {sql_ident(dialect, pk0)} = {pk_value(rows)}")
                probe = (f"SELECT (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(1)} AND {val_cond(col['name'], newval)}) + "
                         f"(1 - (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows)}))")
                expect = "2"
            elif opset == {"insert", "update", "delete"}:
                upd = pick_update(rows + 7)
                if upd is None:
                    return
                col, newval = upd
                inc.append(row_values(table, dialect, rows + 1))
                inc.append(f"UPDATE {table_q} SET {sql_ident(dialect, col['name'])} = {newval} WHERE {sql_ident(dialect, pk0)} = {pk_value(1)}")
                inc.append(f"DELETE FROM {table_q} WHERE {sql_ident(dialect, pk0)} = {pk_value(rows)}")
                probe = (f"SELECT (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(1)} AND {val_cond(col['name'], newval)}) + "
                         f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows)}) + "
                         f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)})")
                expect = "2"
            else:
                return
        case_id = f"{route_id}|{kind}|{table_id}" + (f"|{suffix}" if suffix else "")
        emit({
            "case_id": case_id,
            "source": source,
            "target": "tidb",
            "table": table["table"],
            "source_ddl": source_ddl,
            "target_ddl": target_ddl,
            "setup_sql": setup,
            "incremental_sql": inc,
            "probe_query": probe,
            "probe_expect": expect,
            "query": query,
            "columns": ncols,
            "expected_rows": rows,
        })

    # schema transfer case (matches gen_cases.py case_id shape)
    emit({
        "case_id": f"{route_id}|schema|{table_id}",
        "source": source,
        "target": "tidb",
        "table": table["table"],
        "source_ddl": source_ddl,
        "target_ddl": target_ddl,
        "setup_sql": base_inserts,
        "incremental_sql": [row_values(table, dialect, rows + 1)],
        "probe_query": f"SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)}",
        "probe_expect": "1",
        "query": query,
        "columns": ncols,
        "expected_rows": rows,
    })

    # boundary value cases
    for col in table["columns"]:
        profiles = {
            "integer": ["zero", "min", "max", "negative", "null"],
            "decimal": ["zero", "scale_max", "scale_round", "max", "null"],
            "float": ["zero", "negative", "tiny", "large", "null"],
            "string": ["empty", "ascii", "unicode_cjk", "emoji", "long", "null"],
            "temporal": ["epoch", "far_future", "fractional_second", "null"],
            "boolean": ["false", "true", "null"],
            "binary": ["empty", "bytes", "null"],
            "special": ["empty", "sample", "null"],
        }.get(col["family"], ["null", "sample"])
        for prof in profiles:
            before = len(out)
            make_case("value", f"{col['name']}|{prof}", [], extra_overrides={"column": col, "profile": prof})
            if len(out) == before:
                continue

    # flow cases
    for flow_id, ops in FLOW_OPS.items():
        before = len(out)
        make_case("flow", flow_id, ops)
        if len(out) > before:
            out[-1]["case_id"] = f"{route_id}|flow|{table_id}|{flow_id}"

    # variant: 10 rows snapshot + INSERT/UPDATE/DELETE
    v_rows = 10
    v_setup = materialize(table, dialect, v_rows)
    v_inc = [row_values(table, dialect, v_rows + 1)]
    upd = pick_update(v_rows + 3)
    probe = f"SELECT COUNT(*) FROM {tq} WHERE {pk_cond(v_rows)}"
    expect = "0"
    if upd is not None:
        col, newval = upd
        v_inc.append(f"UPDATE {table_q} SET {sql_ident(dialect, col['name'])} = {newval} "
                     f"WHERE {sql_ident(dialect, pk0)} = {pk_value(1)}")
        probe = (f"SELECT (SELECT COUNT(*) FROM {tq} WHERE {pk_cond(1)} AND {val_cond(col['name'], newval)}) + "
                 f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(v_rows)}) + "
                 f"(SELECT COUNT(*) FROM {tq} WHERE {pk_cond(v_rows + 1)})")
        expect = "2"
    v_inc.append(f"DELETE FROM {table_q} WHERE {sql_ident(dialect, pk0)} = {pk_value(v_rows)}")
    emit({
        "case_id": f"{route_id}|variant|{table_id}|rows10_snapshot_incr",
        "source": source,
        "target": "tidb",
        "table": table["table"],
        "source_ddl": source_ddl,
        "target_ddl": target_ddl,
        "setup_sql": v_setup,
        "incremental_sql": v_inc,
        "probe_query": probe,
        "probe_expect": expect,
        "query": query,
        "columns": ncols,
        "expected_rows": v_rows,
    })

    # variant: empty snapshot followed by incremental inserts
    emit({
        "case_id": f"{route_id}|variant|{table_id}|empty_then_insert",
        "source": source,
        "target": "tidb",
        "table": table["table"],
        "source_ddl": source_ddl,
        "target_ddl": target_ddl,
        "setup_sql": [],
        "incremental_sql": [row_values(table, dialect, 1), row_values(table, dialect, 2)],
        "probe_query": f"SELECT COUNT(*) FROM {tq}",
        "probe_expect": "2",
        "query": query,
        "columns": ncols,
        "expected_rows": 0,
    })

    # variant: boundary + NULL values in the snapshot rows
    boundary = {
        "integer": "max", "decimal": "max", "float": "large", "string": "emoji",
        "temporal": "far_future", "binary": "empty", "special": "sample", "boolean": "true",
    }
    b_overrides = {}
    for col in table["columns"]:
        if col["name"] in pk:
            continue
        prof = boundary.get(col["family"])
        if prof:
            b_overrides[col["name"]] = literal(col["family"], col["sql_type"], dialect, 1, profile=prof)
    if b_overrides:
        b_setup = list(base_inserts)
        b_setup[0] = row_values(table, dialect, 1, overrides=b_overrides)
        emit({
            "case_id": f"{route_id}|variant|{table_id}|boundary_nulls",
            "source": source,
            "target": "tidb",
            "table": table["table"],
            "source_ddl": source_ddl,
            "target_ddl": target_ddl,
            "setup_sql": b_setup,
            "incremental_sql": [row_values(table, dialect, rows + 1)],
            "probe_query": f"SELECT COUNT(*) FROM {tq} WHERE {pk_cond(rows + 1)}",
            "probe_expect": "1",
            "query": query,
            "columns": ncols,
            "expected_rows": rows,
        })
    if source == "pg":
        setup_stmt = f"ALTER TABLE {table_q} REPLICA IDENTITY FULL"
        for case in out:
            case["setup_sql"] = [setup_stmt] + list(case["setup_sql"])
    return out


def extra_variant_cases(table, route_id, source, max_tables_state):
    """crash_resume and ddl_add_column cases using the 7c20b9b contract fields."""
    dialect = table["dialect"]
    if dialect == "oracle":
        return []
    if max_tables_state["count"] >= max_tables_state["max"]:
        return []
    if max_tables_state["per_source"].get(source, 0) >= max_tables_state["per_source_max"]:
        return []
    if dialect == "mssql" and any(_mssql_awkward(c) for c in table["columns"]):
        return []
    pk = table["primary_key"]
    if len(pk) != 1:
        return []
    pk_col = next(c for c in table["columns"] if c["name"] == pk[0])
    if pk_col["family"] not in ("integer", "decimal", "float"):
        return []
    table_id = f"{table['source_id']}.{table['table']}"
    table_q = "{schema}." + sql_ident(dialect, table["table"])
    query, source_query, ncols = build_queries(table)
    source_ddl = build_ddl(table, dialect, target=False)
    target_ddl = build_ddl(table, "mysql", target=True, source_dialect=dialect)
    if not source_ddl or not target_ddl:
        return []

    out = []

    def emit(case):
        if source_query:
            case["source_query"] = source_query
        out.append(oracle_terminate(case))

    total, kill = 1024, 256
    emit({
        "case_id": f"{route_id}|variant|{table_id}|crash_resume",
        "source": source,
        "target": "tidb",
        "table": table["table"],
        "source_ddl": source_ddl,
        "target_ddl": target_ddl,
        "setup_sql": batched_inserts(table, dialect, total),
        "incremental_sql": [],
        "probe_query": f"SELECT COUNT(*) FROM {{schema}}.`{table['table']}`",
        "probe_expect": str(total),
        "query": query,
        "columns": ncols,
        "expected_rows": total,
        "kill_after_rows": kill,
    })

    rows = 5
    base = materialize(table, dialect, rows)
    extra_target = "ALTER TABLE {schema}.`%s` ADD COLUMN `extra` VARCHAR(16) NULL" % table["table"]
    if dialect == "mssql":
        extra_source = "ALTER TABLE {schema}.%s ADD %s VARCHAR(16) NULL" % (
            sql_ident(dialect, table["table"]), sql_ident(dialect, "extra"))
    elif dialect == "postgres":
        extra_source = "ALTER TABLE {schema}.%s ADD COLUMN %s VARCHAR(16) NULL" % (
            sql_ident(dialect, table["table"]), sql_ident(dialect, "extra"))
    else:
        extra_source = "ALTER TABLE {schema}.%s ADD COLUMN %s VARCHAR(16) NULL" % (
            sql_ident(dialect, table["table"]), sql_ident(dialect, "extra"))
    if dialect == "postgres":
        pkref = pk[0]
    else:
        pkref = sql_ident(dialect, pk[0])
    pre_query = query.replace(" ORDER BY ", f" WHERE {pkref} <= {rows} ORDER BY ")
    cols = [sql_ident(dialect, c["name"]) for c in table["columns"]] + [sql_ident(dialect, "extra")]
    vals = [row_tuple(table, dialect, rows + 1)[1:-1], "'x'"]
    inc = "INSERT INTO %s (%s) VALUES (%s)" % (table_q, ", ".join(cols), ", ".join(vals))
    emit({
        "case_id": f"{route_id}|variant|{table_id}|ddl_add_column",
        "source": source,
        "target": "tidb",
        "table": table["table"],
        "source_ddl": source_ddl,
        "target_ddl": target_ddl,
        "setup_sql": base,
        "incremental_sql": [inc],
        "ddl_after_snapshot": [{"target": extra_target, "source": extra_source}],
        "ddl_expect_stop": True,
        "pre_ddl_query": pre_query,
        "pre_ddl_columns": ncols,
        "query": pre_query,
        "columns": ncols,
        "expected_rows": rows,
    })
    if source == "pg":
        setup_stmt = f"ALTER TABLE {table_q} REPLICA IDENTITY FULL"
        for case in out:
            case["setup_sql"] = [setup_stmt] + list(case["setup_sql"])
    max_tables_state["count"] += 1
    max_tables_state["per_source"][source] = max_tables_state["per_source"].get(source, 0) + 1
    return out


def stable_key(case_id):
    return hashlib.sha256(case_id.encode()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--schemas", type=Path, default=HERE / "schemas.json")
    parser.add_argument("--out", type=Path, default=HERE / "pilot-1000.json")
    parser.add_argument("--pilot", type=int, default=1000)
    parser.add_argument("--all", action="store_true", help="export every eligible case")
    parser.add_argument("--extra-variants", action="store_true",
                        help="also export crash_resume / ddl_add_column cases (7c20b9b contract)")
    parser.add_argument("--max-extra-tables", type=int, default=12)
    parser.add_argument("--mssql-query-mode", choices=["exclude", "convert"], default="convert",
                        help="exclude: leave T-SQL datetime/uniqueidentifier out of the comparison query "
                             "(default); convert: wrap them in CONVERT(...) (requires runner to rewrite for TiDB)")
    parser.add_argument("--ratio", default="mysql:35,pg:35,mssql:20,oracle:10")
    args = parser.parse_args()

    global MSSQL_QUERY_MODE
    MSSQL_QUERY_MODE = args.mssql_query_mode
    corpus = json.loads(args.schemas.read_text())
    by_source = {"mysql": [], "pg": [], "mssql": [], "oracle": []}
    skipped_tables = 0
    for table in corpus["tables"]:
        route = {
            "mysql": "mysql2tidb", "postgres": "pg2tidb",
            "mssql": "mssql2tidb", "oracle": "oracle2tidb",
        }.get(table["dialect"])
        if not route:
            continue
        if table["dialect"] in ("mysql", "postgres"):
            if not eligible(table):
                skipped_tables += 1
                continue
        elif table["dialect"] in ("mssql", "oracle"):
            table = lowercase_table(table)
            if not eligible_external(table):
                skipped_tables += 1
                continue
        else:
            continue
        src = {"postgres": "pg"}.get(table["dialect"], table["dialect"])
        by_source[src].extend(export_table_cases(table, route, src))

    extra_cases = []
    if args.extra_variants:
        state = {"count": 0, "max": args.max_extra_tables,
                 "per_source": {}, "per_source_max": max(1, args.max_extra_tables // 3)}
        for table in corpus["tables"]:
            route = {"mysql": "mysql2tidb", "postgres": "pg2tidb", "mssql": "mssql2tidb"}.get(table["dialect"])
            if not route:
                continue
            if table["dialect"] in ("mysql", "postgres"):
                if not eligible(table):
                    continue
            else:
                table = lowercase_table(table)
                if not eligible_external(table):
                    continue
            src = {"postgres": "pg"}.get(table["dialect"], table["dialect"])
            case = extra_variant_cases(table, route, src, state)
            extra_cases.extend(case)
            if state["count"] >= state["max"]:
                break

    ratio = {}
    for part in args.ratio.split(","):
        k, v = part.split(":")
        ratio[k] = int(v)
    selected = []
    if args.all:
        for src in by_source:
            selected.extend(by_source[src])
    else:
        for src, weight in ratio.items():
            cases = sorted(by_source[src], key=lambda c: stable_key(c["case_id"]))
            want = round(args.pilot * weight / 100)
            selected.extend(cases[:want])
    if extra_cases:
        selected.extend(extra_cases)
    selected.sort(key=lambda c: c["case_id"])
    # unique case_ids
    seen = set()
    for c in selected:
        if c["case_id"] in seen:
            raise SystemExit(f"duplicate exported case_id: {c['case_id']}")
        seen.add(c["case_id"])
    payload = {"version": 1, "cases": selected}
    args.out.write_text(json.dumps(payload, ensure_ascii=False, indent=1) + "\n")
    counts = {}
    for c in selected:
        counts[c["source"]] = counts.get(c["source"], 0) + 1
    print(json.dumps({
        "out": str(args.out), "selected": len(selected), "by_source": counts,
        "available": {k: len(v) for k, v in by_source.items()},
        "skipped_tables": skipped_tables,
    }, indent=1, ensure_ascii=False))


if __name__ == "__main__":
    main()
