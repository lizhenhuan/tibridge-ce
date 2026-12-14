#!/usr/bin/env python3
# Copyright 2026 TenSafe, Inc.
"""Download the public table schemas used by the end-to-end case generator.

The corpus is a set of well-known open sample databases. Only CREATE TABLE
statements are consumed by ``extract_schemas.py``; the original files are kept
verbatim in ``ddl/`` so the provenance of every case is auditable. Re-running
this script is a no-op when a file already exists with the recorded sha256.
"""
import hashlib
import json
import sys
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
DDL_DIR = HERE / "ddl"

SOURCES = [
    {
        "id": "pagila_pg",
        "file": "pagila_pg.sql",
        "dialect": "postgres",
        "url": "https://cdn.jsdelivr.net/gh/devrimgunduz/pagila@master/pagila-schema.sql",
        "project": "pagila (PostgreSQL sample DVD rental database)",
        "license": "BSD-3-Clause (pagila project)",
    },
    {
        "id": "sakila_mysql",
        "file": "sakila_mysql.sql",
        "dialect": "mysql",
        "url": "https://raw.githubusercontent.com/jOOQ/sakila/main/mysql-sakila-db/mysql-sakila-schema.sql",
        "project": "sakila (MySQL sample database, jOOQ mirror)",
        "license": "BSD-3-Clause (Oracle sakila sample database)",
    },
    {
        "id": "sakila_pg",
        "file": "sakila_pg.sql",
        "dialect": "postgres",
        "url": "https://raw.githubusercontent.com/jOOQ/sakila/main/postgres-sakila-db/postgres-sakila-schema.sql",
        "project": "sakila for PostgreSQL, jOOQ mirror",
        "license": "BSD-3-Clause (Oracle sakila sample database)",
    },
    {
        "id": "chinook_mysql",
        "file": "chinook_mysql.sql",
        "dialect": "mysql",
        "url": "https://raw.githubusercontent.com/lerocha/chinook-database/master/ChinookDatabase/DataSources/Chinook_MySql.sql",
        "project": "Chinook sample database",
        "license": "MIT",
    },
    {
        "id": "chinook_pg",
        "file": "chinook_pg.sql",
        "dialect": "postgres",
        "url": "https://cdn.jsdelivr.net/gh/lerocha/chinook-database@master/ChinookDatabase/DataSources/Chinook_PostgreSql.sql",
        "project": "Chinook sample database",
        "license": "MIT",
    },
    {
        "id": "chinook_mssql",
        "file": "chinook_mssql.sql",
        "dialect": "mssql",
        "url": "https://raw.githubusercontent.com/lerocha/chinook-database/master/ChinookDatabase/DataSources/Chinook_SqlServer.sql",
        "project": "Chinook sample database",
        "license": "MIT",
    },
    {
        "id": "chinook_oracle",
        "file": "chinook_oracle.sql",
        "dialect": "oracle",
        "url": "https://raw.githubusercontent.com/lerocha/chinook-database/master/ChinookDatabase/DataSources/Chinook_Oracle.sql",
        "project": "Chinook sample database",
        "license": "MIT",
    },
    {
        "id": "employees_mysql",
        "file": "employees_mysql.sql",
        "dialect": "mysql",
        "url": "https://raw.githubusercontent.com/datacharmer/test_db/master/employees.sql",
        "project": "MySQL employees sample database (test_db)",
        "license": "CC-BY-SA-3.0",
    },
    {
        "id": "northwind_mssql",
        "file": "northwind_mssql.sql",
        "dialect": "mssql",
        "url": "https://cdn.jsdelivr.net/gh/microsoft/sql-server-samples@master/samples/databases/northwind-pubs/instnwnd.sql",
        "project": "Northwind sample database (Microsoft sql-server-samples)",
        "license": "MIT",
    },
    {
        "id": "wordpress_mysql",
        "file": "wordpress_schema.php",
        "dialect": "mysql",
        "url": "https://cdn.jsdelivr.net/gh/WordPress/WordPress@master/wp-admin/includes/schema.php",
        "project": "WordPress core schema (wp-admin/includes/schema.php)",
        "license": "GPL-2.0-or-later",
    },
    {
        "id": "oracle_hr",
        "file": "hr_create.sql",
        "dialect": "oracle",
        "url": "https://cdn.jsdelivr.net/gh/oracle-samples/db-sample-schemas@main/human_resources/hr_create.sql",
        "project": "Oracle Database Sample Schemas - Human Resources (HR)",
        "license": "MIT (Oracle db-sample-schemas)",
    },
    {
        "id": "oracle_oe",
        "file": "oe_cre.sql",
        "dialect": "oracle",
        "url": "https://cdn.jsdelivr.net/gh/oracle-samples/db-sample-schemas@main/order_entry/oe_cre.sql",
        "project": "Oracle Database Sample Schemas - Order Entry (OE)",
        "license": "MIT (Oracle db-sample-schemas)",
    },
    {
        "id": "oracle_sh",
        "file": "sh_create.sql",
        "dialect": "oracle",
        "url": "https://cdn.jsdelivr.net/gh/oracle-samples/db-sample-schemas@main/sales_history/sh_create.sql",
        "project": "Oracle Database Sample Schemas - Sales History (SH)",
        "license": "MIT (Oracle db-sample-schemas)",
    },
    {
        "id": "oracle_co",
        "file": "co_create.sql",
        "dialect": "oracle",
        "url": "https://cdn.jsdelivr.net/gh/oracle-samples/db-sample-schemas@main/customer_orders/co_create.sql",
        "project": "Oracle Database Sample Schemas - Customer Orders (CO)",
        "license": "MIT (Oracle db-sample-schemas)",
    },
    {
        "id": "mediawiki_mysql",
        "file": "tables-generated.sql",
        "dialect": "mysql",
        "url": "https://raw.githubusercontent.com/wikimedia/mediawiki/REL1_41/maintenance/tables-generated.sql",
        "project": "MediaWiki core schema (maintenance/tables-generated.sql, REL1_41)",
        "license": "GPL-2.0-or-later",
    },
    {
        "id": "adventureworks_mssql",
        "file": "instawdb.sql",
        "dialect": "mssql",
        "url": "https://cdn.jsdelivr.net/gh/microsoft/sql-server-samples@master/samples/databases/adventure-works/oltp-install-script/instawdb.sql",
        "project": "AdventureWorks OLTP sample database (Microsoft sql-server-samples)",
        "license": "MIT",
    },
]


def sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def fetch(source, force=False):
    target = DDL_DIR / source["id"] / source["file"]
    if target.exists() and not force:
        return sha256(target)
    target.parent.mkdir(parents=True, exist_ok=True)
    request = urllib.request.Request(source["url"], headers={"User-Agent": "tibridge-e2e-corpus"})
    with urllib.request.urlopen(request, timeout=120) as response:
        data = response.read()
    target.write_bytes(data)
    return sha256(target)


def main():
    force = "--force" in sys.argv
    offline = "--offline" in sys.argv
    manifest = []
    for source in SOURCES:
        target = DDL_DIR / source["id"] / source["file"]
        if offline and not target.exists():
            print(f"skip {source['id']:18s} not downloaded", file=sys.stderr)
            continue
        try:
            digest = fetch(source, force=force)
            entry = dict(source, sha256=digest, bytes=target.stat().st_size)
            manifest.append(entry)
            print(f"ok   {source['id']:18s} {entry['bytes']:>8d} bytes  {digest[:12]}")
        except Exception as exc:  # keep going: a missing mirror must not block the rest
            print(f"FAIL {source['id']:18s} {exc}", file=sys.stderr)
    (HERE / "sources.json").write_text(json.dumps(manifest, indent=2) + "\n")
    print(f"wrote {HERE / 'sources.json'} with {len(manifest)} sources")


if __name__ == "__main__":
    main()
