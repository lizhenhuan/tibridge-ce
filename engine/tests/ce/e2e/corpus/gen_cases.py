#!/usr/bin/env python3
# Copyright 2026 TenSafe, Inc.
"""Expand the public schema corpus into a deterministic end-to-end case catalogue.

Each case is one executable unit for the lab runner:

    kind=schema   : create the table on the source, sync it, verify structure+rows
    kind=value    : write one boundary literal into one column, sync, compare
    kind=flow     : run an ordered list of operations (bulk insert, update, delete,
                    DDL change, restart, ...) and assert row-by-row consistency

Cases are expanded across every wired route (forward MySQL/PostgreSQL/SQL Server/
Oracle -> TiDB and reverse TiDB -> PostgreSQL/SQL Server/Oracle). The output is
deterministic: the same corpus and the same script always produce the same
case_id set, so the catalogue can be diffed in review and consumed in batches.
"""
import argparse
import json
import sys
from pathlib import Path

import export_runner_cases as _exporter

HERE = Path(__file__).resolve().parent

ROUTES = [
    {"id": "mysql2tidb", "source": "mysql", "target": "tidb", "direction": "forward"},
    {"id": "pg2tidb", "source": "postgres", "target": "tidb", "direction": "forward"},
    {"id": "mssql2tidb", "source": "mssql", "target": "tidb", "direction": "forward"},
    {"id": "oracle2tidb", "source": "oracle", "target": "tidb", "direction": "forward"},
    {"id": "tidb2pg", "source": "tidb", "target": "postgres", "direction": "reverse"},
    {"id": "tidb2mssql", "source": "tidb", "target": "mssql", "direction": "reverse"},
    {"id": "tidb2oracle", "source": "tidb", "target": "oracle", "direction": "reverse"},
]
FORWARD_BY_DIALECT = {r["source"]: r for r in ROUTES if r["direction"] == "forward"}
REVERSE_ROUTES = [r for r in ROUTES if r["direction"] == "reverse"]

VALUE_PROFILES = {
    "integer": ["zero", "min", "max", "negative", "null"],
    "decimal": ["zero", "scale_max", "scale_round", "max", "null"],
    "float": ["zero", "negative", "tiny", "large", "null"],
    "string": ["empty", "ascii", "unicode_cjk", "emoji", "long", "null"],
    "temporal": ["epoch", "far_future", "fractional_second", "null"],
    "boolean": ["false", "true", "null"],
    "binary": ["empty", "bytes", "null"],
    "special": ["empty", "sample", "null"],
    "other": ["null", "sample"],
}

# Ordered operation flows; each runs against the table created from the corpus.
FLOWS = [
    ("snapshot_bulk_insert", ["snapshot", "insert_batch"]),
    ("snapshot_insert_update_delete", ["snapshot", "insert_batch", "update_rows", "delete_rows", "compare"]),
    ("update_only", ["snapshot", "update_all_rows", "compare"]),
    ("delete_half", ["snapshot", "delete_half_rows", "compare"]),
    ("insert_two", ["snapshot", "insert_batch", "insert_batch", "compare"]),
    ("insert_three", ["snapshot", "insert_batch", "insert_batch", "insert_batch", "compare"]),
    ("update_two", ["snapshot", "update_rows", "update_rows", "compare"]),
    ("duplicate_pk_reject", ["snapshot", "insert_duplicate_pk", "expect_error", "compare"]),
    ("null_roundtrip", ["snapshot", "insert_nulls", "update_to_null", "compare"]),
    ("ddl_add_column_default", ["snapshot", "insert_batch", "alter_add_column_default", "insert_more", "compare"]),
    ("ddl_add_column_nullable", ["snapshot", "insert_batch", "alter_add_column_nullable", "update_rows", "compare"]),
    ("restart_resume", ["snapshot", "insert_batch", "restart_process", "insert_more", "compare"]),
    ("insert_only", ["snapshot", "insert_batch", "compare"]),
    ("update_all_rows", ["snapshot", "update_all_rows", "compare"]),
    ("insert_delete", ["snapshot", "insert_batch", "delete_rows", "compare"]),
    ("update_delete", ["snapshot", "update_rows", "delete_rows", "compare"]),
]
FLOW_PRIORITY = {
    "snapshot_bulk_insert": "P0",
    "snapshot_insert_update_delete": "P0",
    "insert_two": "P0",
    "insert_three": "P0",
    "update_two": "P0",
    "duplicate_pk_reject": "P0",
}

# Scale / operation variants required by the 10k case model:
# table structure x route x variant. `scale_rows` is the snapshot row count.
VARIANTS = [
    ("empty_then_insert", 0, ["snapshot_empty", "insert_batch", "compare"]),
    ("rows10_snapshot_incr", 10, ["snapshot", "insert_batch", "update_rows", "delete_rows", "compare"]),
    ("boundary_nulls", 10, ["snapshot", "insert_boundary", "insert_nulls", "compare"]),
    ("crash_resume", 10, ["snapshot", "insert_batch", "sigkill_applier", "restart_applier", "insert_more", "compare"]),
    ("precreated_target", 10, ["create_target_table", "snapshot", "insert_batch", "compare"]),
]


def norm_table_id(table):
    return f"{table['source_id']}.{table['table']}"


def routes_for(table):
    routes = []
    dialect = table["dialect"]
    forward = FORWARD_BY_DIALECT.get(dialect)
    if forward:
        routes.append(forward)
    # Reverse routes load the table into TiDB first, so any corpus table can run.
    routes.extend(REVERSE_ROUTES)
    return routes


def split_profile(profile_id, column):
    return {
        "id": profile_id,
        "family": column["family"],
        "sql_type": column["sql_type"],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--schemas", type=Path, default=HERE / "schemas.json")
    parser.add_argument("--out", type=Path, default=HERE / "cases.jsonl")
    parser.add_argument("--summary", type=Path, default=HERE / "summary.json")
    args = parser.parse_args()

    corpus = json.loads(args.schemas.read_text())
    tables = corpus["tables"]
    counters = {"schema": 0, "value": 0, "flow": 0, "variant": 0}
    by_route, by_priority = {}, {}
    seen = set()
    lines = []
    matrix_rows = []

    def emit(case, variant="", scale_rows="", runner_contract=""):
        cid = case["case_id"]
        if cid in seen:
            raise SystemExit(f"duplicate case_id: {cid}")
        seen.add(cid)
        counters[case["kind"]] += 1
        by_route[case["route"]["id"]] = by_route.get(case["route"]["id"], 0) + 1
        by_priority[case["priority"]] = by_priority.get(case["priority"], 0) + 1
        lines.append(json.dumps(case, ensure_ascii=False, sort_keys=True))
        matrix_rows.append([
            cid, case["kind"], case["priority"], case["route"]["id"],
            case["route"]["direction"], case["route"]["source"], case["route"]["target"],
            case["table"]["id"], case.get("column", {}).get("name", ""),
            variant, scale_rows, ";".join(case["operations"]), runner_contract,
        ])

    for table in tables:
        table_id = norm_table_id(table)
        routes = routes_for(table)
        for route in routes:
            r = {"id": route["id"], "source": route["source"], "target": route["target"], "direction": route["direction"]}
            runner_ok = "yes" if route["id"] in ("mysql2tidb", "pg2tidb") and (
                _exporter.eligible(table) if table["dialect"] in ("mysql", "postgres") else False
            ) else "no"

            # 1. structure transfer: the corpus table itself, as declared.
            emit({
                "case_id": f"{route['id']}|schema|{table_id}",
                "kind": "schema",
                "priority": "P0",
                "route": r,
                "table": {"id": table_id, "name": table["table"], "dialect": table["dialect"]},
                "operations": ["snapshot", "compare", "insert_batch", "compare"],
            }, variant="schema_transfer", scale_rows="5", runner_contract=runner_ok)

            # 2. boundary values, one column at a time.
            for column in table["columns"]:
                profiles = VALUE_PROFILES.get(column["family"], VALUE_PROFILES["other"])
                for profile_id in profiles:
                    emit({
                        "case_id": f"{route['id']}|value|{table_id}|{column['name']}|{profile_id}",
                        "kind": "value",
                        "priority": "P1",
                        "route": r,
                        "table": {"id": table_id, "name": table["table"], "dialect": table["dialect"]},
                        "column": {"name": column["name"], "sql_type": column["sql_type"], "family": column["family"]},
                        "value_profile": split_profile(profile_id, column),
                        "operations": ["snapshot", "insert_profile_value", "compare"],
                    }, variant=f"value:{column['name']}:{profile_id}", scale_rows="5", runner_contract=runner_ok)

            # 3. operation flows over the real table shape.
            for flow_id, ops in FLOWS:
                emit({
                    "case_id": f"{route['id']}|flow|{table_id}|{flow_id}",
                    "kind": "flow",
                    "priority": FLOW_PRIORITY.get(flow_id, "P2"),
                    "route": r,
                    "table": {"id": table_id, "name": table["table"], "dialect": table["dialect"]},
                    "flow": flow_id,
                    "operations": ops,
                }, variant=flow_id, scale_rows="5", runner_contract=runner_ok)

            # 4. scale / operation variants (structure x route x variant).
            for variant_id, scale_rows, ops in VARIANTS:
                emit({
                    "case_id": f"{route['id']}|variant|{table_id}|{variant_id}",
                    "kind": "variant",
                    "priority": "P0" if variant_id in ("rows10_snapshot_incr", "empty_then_insert") else "P1",
                    "route": r,
                    "table": {"id": table_id, "name": table["table"], "dialect": table["dialect"]},
                    "variant": variant_id,
                    "scale_rows": scale_rows,
                    "operations": ops,
                }, variant=variant_id, scale_rows=str(scale_rows), runner_contract=runner_ok)

    args.out.write_text("\n".join(lines) + "\n")
    csv_path = args.out.parent / "matrix.csv"
    import csv as _csv
    with csv_path.open("w", newline="") as handle:
        writer = _csv.writer(handle)
        writer.writerow(["case_id", "kind", "priority", "route", "direction", "source", "target",
                         "table", "column", "variant", "scale_rows", "operations", "runner_contract"])
        writer.writerows(matrix_rows)
    summary = {
        "tables": len(tables),
        "columns": sum(len(t["columns"]) for t in tables),
        "routes": [r["id"] for r in ROUTES],
        "total_cases": len(lines),
        "by_kind": counters,
        "by_route": dict(sorted(by_route.items())),
        "by_priority": dict(sorted(by_priority.items())),
        "sources": sorted({t["source_id"] for t in tables}),
    }
    args.summary.write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n")
    print(json.dumps(summary, indent=2, ensure_ascii=False))
    if len(lines) < 10000:
        print(f"WARNING: only {len(lines)} cases generated (< 10000)", file=sys.stderr)


if __name__ == "__main__":
    main()
