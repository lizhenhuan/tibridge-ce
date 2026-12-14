# TiBridge E2E case corpus (10k+)

Data-driven end-to-end catalogue built from **real public table schemas**. It is
the input for the 231 lab runner: every line in `cases.jsonl.gz` is one
executable case with a deterministic `case_id`.

## Pipeline

```bash
python3 fetch_corpus.py --offline   # (optional) refresh sources.json from ddl/
python3 extract_schemas.py          # ddl/*.sql -> schemas.json (normalized tables)
python3 gen_cases.py                # schemas.json -> cases.jsonl + summary.json
gzip -9 -k -f cases.jsonl
python3 verify_corpus.py            # uniqueness / referential / determinism check
```

`fetch_corpus.py` (without `--offline`) downloads the upstream DDL into `ddl/`;
the copies in this directory are pinned by sha256 in `sources.json`.

## Corpus (v1)

| source_id | project | dialect | tables | columns | license |
| --- | --- | --- | ---: | ---: | --- |
| `sakila_mysql` | Oracle sakila sample DB (jOOQ mirror) | MySQL | 16 | 89 | BSD-3-Clause |
| `sakila_pg` | sakila for PostgreSQL (jOOQ mirror) | PostgreSQL | 15 | 86 | BSD-3-Clause |
| `pagila_pg` | pagila DVD rental | PostgreSQL | 16 | 93 | BSD-3-Clause |
| `chinook_mysql` / `_pg` / `_mssql` / `_oracle` | Chinook | MySQL/PG/MSSQL/Oracle | 11/11/11/10 | 64/64/64/61 | MIT |
| `employees_mysql` | MySQL employees test_db | MySQL | 6 | 24 | CC-BY-SA-3.0 |
| `northwind_mssql` | Northwind (Microsoft samples) | SQL Server | 13 | 88 | MIT |
| `wordpress_mysql` | WordPress core schema | MySQL | 18 | 133 | GPL-2.0-or-later |

Total: **127 tables / 766 columns**. PostgreSQL partition child tables declared
through `ATTACH PARTITION` are folded into their parent; primary keys declared
via `ALTER TABLE` are resolved, so every corpus table has a primary key.

## Case catalogue (v1)

**21,720 cases** across 7 wired routes (`mysql2tidb`, `pg2tidb`,
`mssql2tidb`, `oracle2tidb`, `tidb2pg`, `tidb2mssql`, `tidb2oracle`).

| kind | count | what it executes |
| --- | ---: | --- |
| `schema` | 508 | create the corpus table on the source, snapshot + incremental insert, compare structure and rows |
| `value` | 16,132 | write one boundary literal (`zero`, `min`, `max`, `negative`, `null`, `empty`, `unicode_cjk`, `emoji`, `long`, `epoch`, `far_future`, ...) into one column, sync, compare |
| `flow` | 5,080 | ordered operation sequences: snapshot+insert, update, delete, truncate/refill, duplicate-PK reject, null roundtrip, DDL add column (default/nullable), restart+resume |

| priority | count | meaning |
| --- | ---: | --- |
| `P0` | 2,540 | smoke tier — structure transfer + core flows; run first on 231 |
| `P1` | 16,132 | per-column boundary values |
| `P2` | 3,048 | remaining flows (DDL evolution, restart, null roundtrip, ...) |

Case record:

```json
{
  "case_id": "mysql2tidb|value|sakila_mysql.film|title|emoji",
  "kind": "value",
  "priority": "P1",
  "route": {"id": "mysql2tidb", "source": "mysql", "target": "tidb", "direction": "forward"},
  "table": {"id": "sakila_mysql.film", "name": "film", "dialect": "mysql"},
  "column": {"name": "title", "sql_type": "VARCHAR(255)", "family": "string"},
  "value_profile": {"id": "emoji", "family": "string", "sql_type": "VARCHAR(255)"},
  "operations": ["snapshot", "insert_profile_value", "compare"]
}
```

## Adding schemas

1. Drop the DDL into `ddl/` and add its entry (url, project, license, dialect)
   to `SOURCES` in `fetch_corpus.py`.
2. Run the pipeline; the case count scales with `tables × columns × routes`.
3. Commit `ddl/`, `sources.json`, `schemas.json`, `cases.jsonl.gz`,
   `summary.json`. `verify_corpus.py` guards against stale or duplicate output.
