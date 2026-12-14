# Reverse (TiDB -> PostgreSQL / SQL Server / Oracle) export plan

Status: **provisional export ready** — `export_reverse_cases.py` produces
`reverse-all.json.gz` (schema/flow/variant, no boundary-value cases yet) using
the forward contract field names; field names/quoting will be confirmed once
超级-ds-flash publishes the runner's reverse branch (`source=tidb`) contract.
Nothing here runs against 231 yet.

Current provisional export: **6,664 cases** (pg 2,248 / mssql 2,232 / oracle
2,184; schema 833 / flow 4,165 / variant 1,666), every `case_id` already
present in `matrix.csv` (`tidb2pg|...` / `tidb2mssql|...` / `tidb2oracle|...`).
Tables with types that have no target mapping (e.g. JSON to MSSQL/Oracle,
TIME to Oracle, spatial) are skipped per target (83 / 85 / 91).

## Cases

Same corpus tables, opposite direction: source is TiDB (pre-created by the
runner from a TiDB DDL), target is one of `postgres`, `mssql`, `oracle`
(pre-created per `COMPATIBILITY.md`, see `engine/tests/ce/e2e/matrix_reverse.go`).

Per table x target:

| kind | what it does |
| --- | --- |
| `schema` | create TiDB table + target table, snapshot, insert/update/delete, row-by-row compare |
| `value` | per-column boundary literals valid for the TiDB source type |
| `flow` | insert_only / update_only / delete_half / truncate_refill / null_roundtrip |
| `variant` | rows10_snapshot_incr, boundary_nulls, empty_then_insert |

## Type map (TiDB DDL -> target DDL)

Mirrors `ReverseMatrix()`:

| TiDB | PostgreSQL | SQL Server | Oracle |
| --- | --- | --- | --- |
| `INT` | `INTEGER` | `INT` | `NUMBER(10,0)` |
| `BIGINT` | `BIGINT` | `BIGINT` | `NUMBER(19,0)` |
| `DECIMAL(p,s)` | `NUMERIC(p,s)` | `DECIMAL(p,s)` | `NUMBER(p,s)` |
| `VARCHAR(n)` | `VARCHAR(n)` | `NVARCHAR(n)` | `VARCHAR2(n CHAR)` |
| `VARBINARY(n)` | `BYTEA` | `VARBINARY(n)` | `RAW(n)` |
| `LONGBLOB` | `BYTEA` | `VARBINARY(MAX)` | `BLOB` |
| `TEXT`/`LONGTEXT` | `TEXT` | `NVARCHAR(MAX)` | `CLOB` |
| `DATE` | `DATE` | `DATE` | `DATE` |
| `DATETIME` | `TIMESTAMP(6)` | `DATETIME2(7)` | `TIMESTAMP(6)` |
| `TIME` | `TIME` | `TIME` | (skip: no TIME) |
| `JSON` | `JSONB` | (skip) | (skip) |
| `TINYINT(1)` bool | `BOOLEAN` | `BIT` | `NUMBER(1)` |

Oracle folds unquoted identifiers to upper case; keep target DDL identifiers
quoted lower case (same as the forward Oracle source export) so the shared
`query` stays valid on TiDB and the target.

## Open contract questions for the runner reverse branch

1. Field names for source/target DDL: same (`source_ddl` = TiDB DDL,
   `target_ddl` = pre-created target DDL)?
2. `query` dialect: if one shared query string is used, unquoted lower-case
   identifiers are required (Oracle needs quoted lower case -> may need a
   `target_query` field or per-target quoting).
3. `probe_query` / `probe_expect`: same `SELECT COUNT(*)` contract?
4. Whether the runner pre-creates target tables before applier start (forward
   `target_ddl` runs before sync, so assuming yes).
5. `expected_rows` semantics for empty snapshot (0) and whether `kill_after_rows`
   / DDL drift are supported on reverse routes (likely later).

Once answered, `export_runner_cases.py --reverse` emits `reverse-all.json.gz`
and `verify_corpus.py` cross-checks ids against `matrix.csv` (reverse rows
already exist there: 7,719 per reverse route in the catalogue today).
