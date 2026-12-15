#!/usr/bin/env python3
# Copyright 2026 TenSafe, Inc.
"""Refresh sources.json with table counts and the expected_unsupported list.

A table is listed under ``expected_unsupported`` (with a reason) when the
runner-export cannot express it: no primary key, reserved/invalid identifiers,
a column type without a TiDB mapping, or a dialect/target the external runner
does not wire yet. Nothing is dropped silently.
"""
import collections
import json
from pathlib import Path

import export_runner_cases as ex

HERE = Path(__file__).resolve().parent


def reasons_for(table):
    dialect = table["dialect"]
    reasons = []
    if not table["primary_key"]:
        reasons.append("no_primary_key")
    if dialect not in ("mysql", "postgres", "mssql", "oracle"):
        return sorted(set(reasons + ["dialect_not_in_runner_contract"]))
    norm = ex.lowercase_table(table) if dialect in ("mssql", "oracle") else table
    if norm["table"] in ex.RESERVED:
        reasons.append("reserved_identifier")
    elif not ex.IDENT.match(norm["table"]):
        reasons.append("invalid_identifier")
    for col in norm["columns"]:
        if col["name"] in ex.RESERVED:
            reasons.append("reserved_identifier")
            break
        if not ex.IDENT.match(col["name"]):
            reasons.append("invalid_identifier")
            break
    if ex.has_mssql_rowversion(table):
        reasons.append("mssql_rowversion_unsupported")
        return sorted(set(reasons))
    if ex.has_enum_set(table):
        reasons.append("enum_set_unsupported")
        return sorted(set(reasons))
    if ex.has_mssql_xml(table):
        reasons.append("mssql_xml_unsupported")
        return sorted(set(reasons))
    if ex.has_oracle_interval(table):
        reasons.append("oracle_interval_unsupported")
        return sorted(set(reasons))
    if ex.has_spatial(table):
        reasons.append("spatial_unsupported")
        return sorted(set(reasons))
    ok = ex.eligible(table) if dialect in ("mysql", "postgres") else ex.eligible_external(norm)
    if not ok and not reasons:
        for col in norm["columns"]:
            if not ex.map_type(col["sql_type"], col["family"]):
                reasons.append(f"no_tidb_mapping:{col['name']}:{col['sql_type'] or 'unknown'}")
                break
        if not reasons:
            reasons.append("not_exportable")
    return sorted(set(reasons))


def main():
    corpus = json.loads((HERE / "schemas.json").read_text())
    tables = corpus["tables"]
    existing = json.loads((HERE / "sources.json").read_text())
    by_id = {entry["id"]: entry for entry in existing}
    first_by_source = {}
    for table in tables:
        first_by_source.setdefault(table["source_id"], table)
    excluded = collections.defaultdict(list)
    for table in tables:
        reasons = reasons_for(table)
        if reasons:
            excluded[table["source_id"]].append({"table": table["table"], "reason": ",".join(reasons)})
    out, seen = [], set()
    for source_id, table in sorted(first_by_source.items()):
        entry = dict(by_id.get(source_id, {
            "id": source_id, "dialect": table["dialect"], "project": table["project"],
            "license": table["license"], "url": table["url"],
        }))
        entry["tables"] = sum(1 for t in tables if t["source_id"] == source_id)
        entry["expected_unsupported"] = excluded.get(source_id, [])
        out.append(entry)
        seen.add(source_id)
    for entry in existing:
        if entry["id"] not in seen:
            out.append(entry)
    (HERE / "sources.json").write_text(json.dumps(out, indent=2, ensure_ascii=False) + "\n")
    total_excluded = sum(len(e.get("expected_unsupported", [])) for e in out)
    print(f"sources.json: {len(out)} sources, {total_excluded} expected_unsupported tables")


if __name__ == "__main__":
    main()
