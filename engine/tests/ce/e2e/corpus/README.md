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

`fetch_corpus.py` (without `--offline`) downloads each upstream DDL into
`ddl/<source_id>/<file>` next to a `SOURCE.json` (project, url, license,
sha256); `sources.json` is the flattened manifest. Flink CDC statements live in
`ddl/flinkcdc_candidates.json` with per-statement `repo`, `repo_commit`,
`source_path` and license (`Apache-2.0`).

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

Additional permissive corpora: Oracle sample schemas HR/OE/SH/CO (MIT),
AdventureWorks OLTP (MIT, 71 tables), MediaWiki REL1_41 schema (GPL-2.0+,
same terms as WordPress), plus **Flink CDC test-resource DDLs** (`ddl/flinkcdc_candidates.json`, 102
`CREATE TABLE` statements from `flink-cdc@53c2fb97` and
`flink-cdc-connectors@bb7a7b8c`, Apache-2.0): mysql / postgres / oracle /
sqlserver / tidb `full_types`, `charset_test`, `customer` (incl. no-PK and
reserved-word tables), `inventory`, `user_1/user_2` DDL evolution, etc.

Total: **364 tables / 2,529 columns** (49 sources). PostgreSQL partition child tables declared
through `ATTACH PARTITION` are folded into their parent; primary keys declared
via `ALTER TABLE` are resolved. 168 tables have a primary key; the 41 Flink
test tables without one are kept on purpose as "must be rejected" shapes.

## Case catalogue (v1)

**78,030 cases** across 7 wired routes (`mysql2tidb`, `pg2tidb`,
`mssql2tidb`, `oracle2tidb`, `tidb2pg`, `tidb2mssql`, `tidb2oracle`).

| kind | count | what it executes |
| --- | ---: | --- |
| `schema` | 1,444 | create the corpus table on the source, snapshot + incremental insert, compare structure and rows |
| `value` | 49,150 | write one boundary literal (`zero`, `min`, `max`, `negative`, `null`, `empty`, `unicode_cjk`, `emoji`, `long`, `epoch`, `far_future`, ...) into one column, sync, compare |
| `flow` | 20,216 | ordered operation sequences: snapshot+insert, update, delete, truncate/refill, duplicate-PK reject, null roundtrip, DDL add column (default/nullable), restart+resume |
| `variant` | 7,220 | scale/operation variants per table x route: `empty_then_insert` (0 rows), `rows10_snapshot_incr` (10 rows + INSERT/UPDATE/DELETE), `boundary_nulls` (boundaries + NULL), `crash_resume` (SIGKILL + resume), `precreated_target` (target table pre-created) |

| priority | count | meaning |
| --- | ---: | --- |
| `P0` | 10,108 | smoke tier — structure transfer + core flows; run first on 231 |
| `P1` | 53,482 | per-column boundary values |
| `P2` | 11,552 | remaining flows (DDL evolution, restart, null roundtrip, ...) |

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

## Runner export (pilot)

`export_runner_cases.py` converts corpus tables into the JSON contract consumed
by `TestExternalMatrixCases` (`matrix_external_test.go`): `source_ddl`,
`target_ddl`, `setup_sql`, `incremental_sql`, `probe_query`, `probe_expect`,
`query`, `columns`, `expected_rows`, all with `{schema}` placeholders.

```bash
python3 export_runner_cases.py --out pilot-1000.json         # 350 mysql / 350 pg / 200 mssql / 100 oracle
python3 export_runner_cases.py --out all-forward.json --all  # every eligible forward case
```

`matrix.csv` lists every catalogue case (`case_id, kind, priority, route,
direction, source, target, table, column, variant, scale_rows, operations,
runner_contract`) — 78,030 rows.

`all-forward-with-crash-ddl.json.gz` is the union of the two above: **10,302**
cases (10,278 forward + 24 crash_resume/ddl_add_column), the one-file input for
a full run (`python3 export_runner_cases.py --out all-forward-with-crash-ddl.json --all --extra-variants --max-extra-tables 12 && gzip -9 -k -f all-forward-with-crash-ddl.json`).

`run-corpus.sh` runs a subset on the compose lab (one lab for the whole batch):

```bash
./run-corpus.sh --limit 200 --source mysql --results /tmp/e2e-results
./run-corpus.sh --file pilot-1000.json.gz --source mysql,pg --limit 0
```

`pilot-1000.json.gz` holds the first 1,000 cases (deterministic selection by
sha256 of `case_id`). Exportable forward cases (v7d): mysql 3,668 / pg 1,161 /
mssql 3,426 / oracle 2,023 (**10,278**). The runner currently executes mysql and pg sources into
TiDB; mssql/oracle rows are emitted so the pilot mix is reviewable and are
skipped by the runner (`source ... is not wired into the external runner yet`).
Tables that the runner export cannot express are **not** dropped silently:
`sources.json` lists them per source under `expected_unsupported` with a reason
(`no_primary_key`, `reserved_identifier`, `invalid_identifier`,
`no_tidb_mapping:<column>:<type>`, `dialect_not_in_runner_contract`;
`annotate_sources.py` regenerates the list). Currently 92 tables are excluded:
41 Flink no-PK shapes, reserved-word tables (`with`, WordPress variables),
Spatial/ENUM vector columns, and TiDB-source/TiDB-target rows for routes the
external runner does not wire yet. Re-run order: `extract_schemas.py` →
`annotate_sources.py` → `gen_cases.py` → `export_runner_cases.py` →
`verify_corpus.py`.

## v7 export normalisations

- MySQL/MSSQL string columns carry `COLLATE utf8mb4_bin` on both source and
  TiDB target DDL; `ENUM`/`SET` keep their definition and generated literals use
  the first member.
- Unbounded `NUMBER`/`NUMERIC` map to `BIGINT` and receive integer literals
  (text comparison stays identical between Oracle/PG and TiDB).
- ENUM/SET tables are `expected_unsupported` (TiDB target enum labels fail the
  applier's compatibility check); MSSQL `rowversion/timestamp` tables too.
- Oracle source DDL/setup/incremental/query use unquoted lower-case identifiers
  (Oracle folds to upper case; the same spelling resolves on TiDB).
- MSSQL datetime columns target `DATETIME(3)` (`DATETIME(6)` for `datetime2`);
  T-SQL `datetime`/`uniqueidentifier` columns are synced but **excluded from the
  shared comparison query** because go-mssqldb returns them in a binary/driver
  form that does not match TiDB text (they stay in DDL/setup/incremental).

## Adding schemas

1. Drop the DDL into `ddl/` and add its entry (url, project, license, dialect)
   to `SOURCES` in `fetch_corpus.py`.
2. Run the pipeline; the case count scales with `tables × columns × routes`.
3. Commit `ddl/`, `sources.json`, `schemas.json`, `cases.jsonl.gz`,
   `summary.json`. `verify_corpus.py` guards against stale or duplicate output.
