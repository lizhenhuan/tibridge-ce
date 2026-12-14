#!/usr/bin/env python3
# Copyright 2026 TenSafe, Inc.
"""Provisional reverse (TiDB -> PostgreSQL / SQL Server / Oracle) contract export.

Source is TiDB (DDL and inserts use the forward TiDB DDL); target tables are
pre-created per COMPATIBILITY.md (see engine/tests/ce/e2e/matrix_reverse.go).
The exact field names for the reverse runner branch are not published yet, so
this script uses the forward contract shape and the plan in REVERSE.md. Outputs
``reverse-all.json.gz`` and ``reverse-summary.json``; case_ids match the
``tidb2pg|...`` / ``tidb2mssql|...`` / ``tidb2oracle|...`` rows already present
in matrix.csv.
"""
import argparse
import json
import re
from collections import Counter
from pathlib import Path

import export_runner_cases as ex

HERE = Path(__file__).resolve().parent
TARGETS = {"pg": "tidb2pg", "mssql": "tidb2mssql", "oracle": "tidb2oracle"}
TYPE_ARGS = re.compile(r"\(([^)]*)\)")


def to_target_type(tidb_type, target):
    """Map a TiDB/MySQL type string to the target dialect column type."""
    t = " ".join(tidb_type.lower().split())
    unsigned = "unsigned" in t
    t = re.sub(r"\bunsigned\b", "", t)
    t = " ".join(t.split())
    base = t.split("(")[0].strip()
    m = TYPE_ARGS.search(t)
    args = [a.strip() for a in m.group(1).split(",")] if m else []

    def num(i, default):
        try:
            return int(args[i]) if i < len(args) else default
        except ValueError:
            return default

    if base in ("tinyint", "smallint", "mediumint", "int", "integer", "bigint"):
        if base == "tinyint" and args and num(0, 4) == 1 and not unsigned:
            # boolean-ish column
            return {"pg": "BOOLEAN", "mssql": "BIT", "oracle": "NUMBER(1)"}[target]
        if unsigned:
            if base == "bigint":
                return {"pg": "NUMERIC(20,0)", "mssql": "DECIMAL(20,0)", "oracle": "NUMBER(20,0)"}[target]
            return {"pg": "BIGINT", "mssql": "BIGINT", "oracle": "NUMBER(11,0)"}[target]
        width = {"tinyint": 3, "smallint": 5, "mediumint": 7, "int": 10, "integer": 10, "bigint": 19}[base]
        if target == "pg":
            return {"tinyint": "SMALLINT", "smallint": "SMALLINT", "mediumint": "INTEGER", "int": "INTEGER", "integer": "INTEGER", "bigint": "BIGINT"}[base]
        if target == "mssql":
            return {"tinyint": "SMALLINT", "smallint": "SMALLINT", "mediumint": "INT", "int": "INT", "integer": "INT", "bigint": "BIGINT"}[base]
        return f"NUMBER({width},0)"
    if base in ("decimal", "numeric"):
        p = num(0, 18)
        s = num(1, 0)
        return {"pg": f"NUMERIC({p},{s})", "mssql": f"DECIMAL({p},{s})", "oracle": f"NUMBER({p},{s})"}[target]
    if base == "float":
        return {"pg": "REAL", "mssql": "REAL", "oracle": "BINARY_FLOAT"}[target]
    if base == "double":
        return {"pg": "DOUBLE PRECISION", "mssql": "FLOAT", "oracle": "BINARY_DOUBLE"}[target]
    if base in ("char", "varchar", "string"):
        n = num(0, 1)
        kind = "CHAR" if base == "char" else "VARCHAR"
        if target == "pg":
            return f"{kind}({n})"
        if target == "mssql":
            return f"{'NCHAR' if kind == 'CHAR' else 'NVARCHAR'}({n})"
        return f"{'CHAR' if kind == 'CHAR' else 'VARCHAR2'}({n} CHAR)"
    if base in ("text", "tinytext", "mediumtext", "longtext"):
        return {"pg": "TEXT", "mssql": "NVARCHAR(MAX)", "oracle": "CLOB"}[target]
    if base in ("binary", "varbinary"):
        n = num(0, 1)
        return {"pg": "BYTEA", "mssql": f"VARBINARY({n})", "oracle": f"RAW({n})"}[target]
    if base in ("blob", "tinyblob", "mediumblob", "longblob"):
        return {"pg": "BYTEA", "mssql": "VARBINARY(MAX)", "oracle": "BLOB"}[target]
    if base == "date":
        return "DATE"
    if base in ("datetime", "timestamp"):
        return {"pg": "TIMESTAMP(6)", "mssql": "DATETIME2(7)", "oracle": "TIMESTAMP(6)"}[target]
    if base == "time":
        return None if target == "oracle" else "TIME"
    if base == "json":
        return "JSONB" if target == "pg" else None
    return None


def build_reverse_ddl(table, target, source=False):
    cols = []
    for col in table["columns"]:
        if source:
            typ = ex.map_type(col["sql_type"], col["family"])
        else:
            tidb_type = ex.map_type(col["sql_type"], col["family"])
            typ = to_target_type(tidb_type, target) if tidb_type else None
        if not typ:
            return None
        null = "" if col["nullable"] else " NOT NULL"
        cols.append(f"  {col['name']} {typ}{null}")
    pk = table["primary_key"]
    if pk:
        cols.append("  PRIMARY KEY (" + ", ".join(pk) + ")")
    q = ("{schema}.`" + table["table"] + "`") if source else ("{schema}." + table["table"])
    return f"CREATE TABLE {q} (\n" + ",\n".join(cols) + "\n)"


def eligible_reverse(table, target):
    if not table["primary_key"]:
        return False
    if not ex.IDENT.match(table["table"]) or table["table"] in ex.RESERVED:
        return False
    for col in table["columns"]:
        if not ex.IDENT.match(col["name"]) or col["name"] in ex.RESERVED:
            return False
        tidb_type = ex.map_type(col["sql_type"], col["family"])
        if not tidb_type or not to_target_type(tidb_type, target):
            return False
    return True


def export_table_reverse(table, target):
    route_id = TARGETS[target]
    source_ddl = build_reverse_ddl(table, target, source=True)
    target_ddl = build_reverse_ddl(table, target, source=False)
    if not source_ddl or not target_ddl:
        return []
    dialect = "mysql"
    table_id = f"{table['source_id']}.{table['table']}"
    table_q = "{schema}.`%s`" % table["table"]
    pk = table["primary_key"]
    pk0 = pk[0]
    all_cols = ", ".join(c["name"] for c in table["columns"])
    query = f"SELECT {all_cols} FROM {table_q} ORDER BY " + ", ".join(pk)
    rows = 5
    base = ex.materialize(table, dialect, rows)
    out = []

    def emit(suffix, kind, setup, inc, expected_rows, probe):
        out.append({
            "case_id": f"{route_id}|{kind}|{table_id}" + (f"|{suffix}" if suffix else ""),
            "source": "tidb",
            "target": target,
            "table": table["table"],
            "source_ddl": source_ddl,
            "target_ddl": target_ddl,
            "setup_sql": setup,
            "incremental_sql": inc,
            "probe_query": f"SELECT COUNT(*) FROM {table_q}",
            "probe_expect": str(probe),
            "query": query,
            "columns": len(table["columns"]),
            "expected_rows": expected_rows,
        })

    emit("", "schema", base, [ex.row_values(table, dialect, rows + 1)], rows, rows + 1)
    # flows
    flow_inc = {
        "snapshot_bulk_insert": ([ex.row_values(table, dialect, rows + 1)], rows + 1),
        "insert_only": ([ex.row_values(table, dialect, rows + 1)], rows + 1),
        "snapshot_insert_update_delete": ([
            ex.row_values(table, dialect, rows + 1),
            f"UPDATE {table_q} SET `{table['columns'][-1]['name']}` = {ex.literal(table['columns'][-1]['family'], table['columns'][-1]['sql_type'], dialect, rows + 3)} WHERE `{pk0}` = {pk_value(table, pk0, 1)}",
            f"DELETE FROM {table_q} WHERE `{pk0}` = {pk_value(table, pk0, rows)}",
        ], rows),
        "update_only": ([
            f"UPDATE {table_q} SET `{table['columns'][-1]['name']}` = {ex.literal(table['columns'][-1]['family'], table['columns'][-1]['sql_type'], dialect, rows + 3)} WHERE `{pk0}` = {pk_value(table, pk0, 1)}",
        ], rows),
        "delete_half": ([f"DELETE FROM {table_q} WHERE `{pk0}` = {pk_value(table, pk0, rows)}"], rows - 1),
    }
    for flow_id, (inc, expected) in flow_inc.items():
        emit(flow_id, "flow", base, inc, rows, expected)

    # variants: empty_then_insert + rows10_snapshot_incr
    emit("empty_then_insert", "variant", [], [ex.row_values(table, dialect, 1), ex.row_values(table, dialect, 2)], 0, 2)
    v_rows = 10
    emit("rows10_snapshot_incr", "variant", ex.materialize(table, dialect, v_rows),
         [ex.row_values(table, dialect, v_rows + 1),
          f"DELETE FROM {table_q} WHERE `{pk0}` = {pk_value(table, pk0, v_rows)}"], v_rows, v_rows)
    return out


def pk_value(table, pk0, row):
    col = next(c for c in table["columns"] if c["name"] == pk0)
    if col["family"] == "string":
        return f"'k{row}'"
    return str(row)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--schemas", type=Path, default=HERE / "schemas.json")
    parser.add_argument("--out", type=Path, default=HERE / "reverse-all.json")
    args = parser.parse_args()
    corpus = json.loads(args.schemas.read_text())
    cases, per_target = [], Counter()
    skipped = Counter()
    for table in corpus["tables"]:
        for target in ("pg", "mssql", "oracle"):
            if not eligible_reverse(table, target):
                skipped[target] += 1
                continue
            exported = export_table_reverse(table, target)
            if exported:
                cases.extend(exported)
                per_target[target] += len(exported)
    cases.sort(key=lambda c: c["case_id"])
    if len({c["case_id"] for c in cases}) != len(cases):
        raise SystemExit("duplicate reverse case_id")
    args.out.write_text(json.dumps({"version": 1, "cases": cases}, ensure_ascii=False, indent=1) + "\n")
    summary = {
        "provisional": True,
        "total_cases": len(cases),
        "by_target": dict(per_target),
        "by_kind": dict(Counter(c["case_id"].split("|")[1] for c in cases)),
        "skipped_tables": dict(skipped),
    }
    (HERE / "reverse-summary.json").write_text(json.dumps(summary, indent=2) + "\n")
    print(json.dumps(summary, indent=1))


if __name__ == "__main__":
    main()
