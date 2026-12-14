#!/usr/bin/env python3
# Copyright 2026 TenSafe, Inc.
"""Group pilot run results by case_id and attribute failures.

Accepts either a results directory of per-case ``*.json`` report files (as the
external runner writes: ``{"case_id":..., "result":"pass|fail", "error":...}``)
or a ``summary.csv`` with ``case_id`` and a result/status column. Outputs a
human-readable roll-up (by source, kind, table, error signature) plus
``failures.csv`` with case_id, source, kind, table, variant, error.
"""
import argparse
import collections
import csv
import gzip
import json
import re
from pathlib import Path

HERE = Path(__file__).resolve().parent


def load_cases(path):
    raw = Path(path).read_bytes()
    if str(path).endswith(".gz"):
        raw = gzip.decompress(raw)
    payload = json.loads(raw)
    cases = payload["cases"] if isinstance(payload, dict) else payload
    return {c["case_id"]: c for c in cases}


def load_results(path):
    """Return {case_id: (result, error, duration_ms)}."""
    p = Path(path)
    results = {}
    if p.is_dir():
        for report in p.rglob("*.json"):
            try:
                data = json.loads(report.read_text())
            except Exception:
                continue
            cid = data.get("case_id") or report.stem
            res = str(data.get("result", "")).lower()
            if res not in ("pass", "fail"):
                if "error" in data or data.get("consistent") is False:
                    res = "fail"
                elif data.get("consistent") is True:
                    res = "pass"
            results[cid] = (res, str(data.get("error", "")), data.get("duration_ms"))
        return results
    # summary csv
    with p.open(newline="") as handle:
        reader = csv.DictReader(handle)
        for row in reader:
            cid = row.get("case_id") or row.get("id") or row.get("name")
            if not cid:
                continue
            res = (row.get("result") or row.get("status") or row.get("outcome") or "").strip().lower()
            if res in ("passed", "success", "ok"):
                res = "pass"
            if res in ("failed", "error", "failure"):
                res = "fail"
            err = row.get("error", "")
            try:
                dur = float(row.get("duration_ms") or row.get("duration") or 0) or None
            except ValueError:
                dur = None
            results[cid] = (res, err, dur)
    return results


def signature(error):
    text = re.sub(r"\s+", " ", error or "").strip()
    text = re.sub(r"mx_[0-9a-f]{6,}", "mx_<id>", text)
    text = re.sub(r"\b\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}:\d{2}(?:\.\d+)?\b", "<ts>", text)
    text = re.sub(r"\d+", "N", text)
    return text[:160] or "(no error text)"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cases", default=str(HERE / "pilot-1000.json.gz"))
    parser.add_argument("--results", required=True, help="results dir or summary.csv")
    parser.add_argument("--out", default=str(HERE / "failures.csv"))
    args = parser.parse_args()

    cases = load_cases(args.cases)
    results = load_results(args.results)
    by_source = collections.defaultdict(lambda: collections.Counter())
    by_kind = collections.defaultdict(lambda: collections.Counter())
    by_table = collections.Counter()
    errors = collections.Counter()
    failures = []
    durations = []

    for cid, (res, err, dur) in results.items():
        case = cases.get(cid, {})
        parts = cid.split("|")
        kind = case.get("kind") or (parts[1] if len(parts) > 1 else "?")
        source = case.get("source") or (parts[0].replace("2tidb", "") if parts else "?")
        table = (case.get("table") or {}).get("id") if isinstance(case.get("table"), dict) else (parts[2] if len(parts) > 2 else "?")
        variant = parts[-1] if len(parts) > 2 else ""
        if dur:
            durations.append((dur, cid))
        key = res if res in ("pass", "fail", "skip") else "other"
        by_source[source][key] += 1
        by_kind[kind][key] += 1
        if key == "fail":
            by_table[table] += 1
            errors[signature(err)] += 1
            failures.append([cid, source, kind, table, variant, (err or "").replace("\n", " ")[:400]])

    print(f"results: {len(results)} (cases catalogue: {len(cases)})")
    for label, bucket in (("source", by_source), ("kind", by_kind)):
        print(f"\nby {label}:")
        for name, counter in sorted(bucket.items()):
            print(f"  {name:10s} pass={counter['pass']:5d} fail={counter['fail']:5d} skip={counter['skip']:4d}")
    if failures:
        print("\ntop failing tables:")
        for table, count in by_table.most_common(15):
            print(f"  {count:4d}  {table}")
        print("\ntop error signatures:")
        for sig, count in errors.most_common(15):
            print(f"  {count:4d}  {sig}")
        with open(args.out, "w", newline="") as handle:
            writer = csv.writer(handle)
            writer.writerow(["case_id", "source", "kind", "table", "variant", "error"])
            writer.writerows(failures)
        print(f"\nwrote {args.out} ({len(failures)} failures)")
    if durations:
        slow = sorted(durations, reverse=True)[:10]
        print("\nslowest cases:")
        for dur, cid in slow:
            print(f"  {dur:10.0f} ms  {cid}")


if __name__ == "__main__":
    main()
