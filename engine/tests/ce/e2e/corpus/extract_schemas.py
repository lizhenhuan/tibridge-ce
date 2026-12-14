#!/usr/bin/env python3
# Copyright 2026 TenSafe, Inc.
"""Extract normalized table schemas from the downloaded public DDL corpus.

The parser only needs to understand enough of each dialect to recover
(table name, columns with type/nullability/default, primary key, unique keys,
indexes). It is deliberately tolerant: anything it cannot classify is kept in
``extra`` so a skipped construct is visible in schemas.json instead of being
silently dropped.
"""
import json
import re
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
DDL_DIR = HERE / "ddl"

CONSTRAINT_WORDS = (
    "NOT", "NULL", "DEFAULT", "PRIMARY", "AUTO_INCREMENT", "AUTOINCREMENT",
    "UNIQUE", "COMMENT", "REFERENCES", "ON", "COLLATE", "CONSTRAINT", "CHECK",
    "GENERATED", "IDENTITY", "ENABLE", "ENFORCED", "ROWGUIDCOL", "SPARSE",
    "FILESTREAM", "PERSISTED", "MASKED", "ENCRYPTED", "COLUMN_SET",
)

TYPE_ARGS = re.compile(r"\(([^)]*)\)")

TYPE_ALIAS_RE = re.compile(
    r"CREATE\s+TYPE\s+(?:\[?dbo\]?\.)?\[?(\w+)\]?\s+FROM\s+([\w\[\]]+(?:\s*\([^)]*\))?)", re.I)


def type_aliases(text: str):
    aliases = {}
    for m in TYPE_ALIAS_RE.finditer(text):
        aliases[m.group(1).lower()] = m.group(2)
    return aliases


def resolve_aliases(columns, aliases):
    for col in columns:
        base = col["sql_type"].split("(")[0].strip().strip('[]"`').lower()
        if base in aliases:
            rest = col["sql_type"][len(base):]
            # keep any precision/scale suffix from the column declaration if present
            resolved = aliases[base]
            if not TYPE_ARGS.search(resolved) and TYPE_ARGS.search(col["sql_type"]):
                resolved = resolved + col["sql_type"][col["sql_type"].index("("):]
            col["sql_type"] = resolved
            col["family"] = type_family(resolved)


def strip_sql_comments(text: str) -> str:
    text = re.sub(r"/\*.*?\*/", " ", text, flags=re.S)
    text = re.sub(r"(?m)--[^\n]*", " ", text)
    text = re.sub(r"(?m)^\s*#[^\n]*", " ", text)
    text = re.sub(r"(?im)^\s*rem\b[^\n]*", " ", text)
    return text


def strip_php_noise(text: str) -> str:
    """WordPress keeps DDL inside PHP strings: drop interpolations and quotes."""
    text = re.sub(r"\{\$wpdb->([A-Za-z_]+)\}", r"wp_\1", text)
    text = re.sub(r"\$wpdb->([A-Za-z_]+)", r"wp_\1", text)
    text = re.sub(r"\{\$[^}]*\}", "wp_", text)
    text = text.replace('".', "").replace('"', "'")
    return text


def find_create_tables(text: str):
    """Yield the raw body of each CREATE TABLE statement."""
    pattern = re.compile(r"CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?", re.I)
    pos = 0
    while True:
        m = pattern.search(text, pos)
        if not m:
            return
        i = m.end()
        # skip the table name (possibly schema qualified / quoted)
        depth = 0
        while i < len(text):
            ch = text[i]
            if ch == "(":
                break
            i += 1
        if i >= len(text):
            return
        start = i
        depth = 0
        in_str = None
        while i < len(text):
            ch = text[i]
            if in_str:
                if ch == in_str and text[i - 1] != "\\":
                    in_str = None
            elif ch in ("'", '"', "`"):
                in_str = ch
            elif ch == "(":
                depth += 1
            elif ch == ")":
                depth -= 1
                if depth == 0:
                    break
            i += 1
        head = text[m.end():start].strip()
        head = re.sub(r"\.", ".", head)
        body = text[start + 1:i]
        yield head, body
        pos = i + 1


def split_top_level(body: str):
    parts, cur, depth, in_str = [], [], 0, None
    for idx, ch in enumerate(body):
        if in_str:
            cur.append(ch)
            if ch == in_str and (idx == 0 or body[idx - 1] != "\\"):
                in_str = None
            continue
        if ch in ("'", '"', "`"):
            in_str = ch
            cur.append(ch)
        elif ch == "(":
            depth += 1
            cur.append(ch)
        elif ch == ")":
            depth -= 1
            cur.append(ch)
        elif ch == "," and depth == 0:
            parts.append("".join(cur).strip())
            cur = []
        else:
            cur.append(ch)
    if "".join(cur).strip():
        parts.append("".join(cur).strip())
    return parts


def clean_ident(name: str) -> str:
    name = name.strip()
    name = name.strip("`\"[]")
    if "." in name:
        name = name.split(".")[-1].strip("`\"[]")
    return name


def parse_column(item: str):
    m = re.match(r"^(`[^`]+`|\"[^\"]+\"|\[[^\]]+\]|[A-Za-z_][\w$]*)\s+(.*)$", item, re.S)
    if not m:
        return None
    name = clean_ident(m.group(1))
    rest = m.group(2).strip()
    # type = tokens up to the first constraint keyword (respecting parentheses)
    tokens = []
    depth = 0
    buf = ""
    for ch in rest:
        if ch == "(":
            depth += 1
        elif ch == ")":
            depth -= 1
        if depth == 0 and ch.isspace():
            if buf:
                tokens.append(buf)
                buf = ""
            continue
        buf += ch
    if buf:
        tokens.append(buf)
    type_tokens = []
    for idx, tok in enumerate(tokens):
        kw = tok.upper().rstrip(",")
        if kw in CONSTRAINT_WORDS:
            break
        if kw == "CHARACTER" and idx + 1 < len(tokens) and not tokens[idx + 1].upper().startswith("SET"):
            type_tokens.append(tok)  # CHARACTER VARYING(...)
            continue
        if kw == "CHARACTER":
            break
        type_tokens.append(tok)
    sqltype = " ".join(type_tokens).rstrip(",").strip()
    if sqltype.upper() == "AS" or sqltype.upper().startswith("AS "):
        return None  # computed column: derived, not stored
    upper = rest.upper()
    nullable = "NOT NULL" not in upper
    default = None
    dm = re.search(r"DEFAULT\s+('(?:[^']|'')*'|[\w.()+-]+)", rest, re.I)
    if dm:
        default = dm.group(1)
    comment = None
    cm = re.search(r"COMMENT\s+'((?:[^']|'')*)'", rest, re.I)
    if cm:
        comment = cm.group(1)
    return {
        "name": name,
        "sql_type": sqltype,
        "nullable": nullable,
        "default": default,
        "comment": comment,
        "auto_increment": "AUTO_INCREMENT" in upper or "IDENTITY" in upper,
    }


def parse_body(body: str):
    columns, pk, uniques, indexes, extra = [], [], [], [], []
    for item in split_top_level(body):
        upper = item.upper().lstrip()
        if re.match(r"^(CONSTRAINT\s+\S+\s+)?PRIMARY\s+KEY", upper):
            m = re.search(r"\(([^)]*)\)", item)
            if m:
                pk = [clean_ident(c) for c in m.group(1).split(",") if c.strip()]
            continue
        if re.match(r"^UNIQUE(\s+KEY|\s+INDEX)?\b", upper) or re.search(r"\bUNIQUE\s+KEY\b", upper) or re.search(r"\bUNIQUE\s*\(", upper):
            m = re.search(r"\(([^)]*)\)", item)
            if m:
                uniques.append([clean_ident(c.split("(")[0]) for c in m.group(1).split(",") if c.strip()])
            continue
        if re.match(r"^(CONSTRAINT\s+\S+\s+)?FOREIGN\s+KEY", upper):
            extra.append({"kind": "foreign_key", "raw": item})
            continue
        if re.match(r"^(KEY|INDEX|FULLTEXT(\s+KEY)?|SPATIAL(\s+KEY)?)\b", upper):
            m = re.search(r"\(([^)]*)\)", item)
            if m:
                cols = [clean_ident(c.split("(")[0]) for c in m.group(1).split(",") if c.strip()]
                indexes.append(cols)
            continue
        if re.match(r"^CHECK\b", upper) or re.match(r"^CONSTRAINT\s+\S+\s+CHECK\b", upper):
            continue
        col = parse_column(item)
        if col:
            columns.append(col)
        else:
            extra.append({"kind": "unparsed", "raw": item})
    return columns, pk, uniques, indexes, extra


def type_family(sql_type: str) -> str:
    t = sql_type.upper()
    if any(k in t for k in ("CHAR", "TEXT", "CLOB", "STRING", "ENUM", "SET")):
        return "string"
    if any(k in t for k in ("BLOB", "BINARY", "RAW", "BYTEA", "IMAGE")):
        return "binary"
    if any(k in t for k in ("TIMESTAMP", "DATETIME", "DATE", "TIME")):
        return "temporal"
    if any(k in t for k in ("BOOL", "BIT")):
        return "boolean"
    if any(k in t for k in ("REAL", "FLOAT", "DOUBLE", "MONEY")):
        return "float"
    if any(k in t for k in ("DECIMAL", "NUMERIC", "NUMBER")):
        return "decimal"
    if any(k in t for k in ("JSON", "UUID", "UNIQUEIDENTIFIER")):
        return "special"
    if any(k in t for k in ("INT", "SERIAL", "LONG", "SHORT", "YEAR")):
        return "integer"
    return "other"


ALTER_TABLE_RE = re.compile(r"ALTER\s+TABLE\s+(?:ONLY\s+)?([^\s]+)\s+([\s\S]*?)(?:;|(?m:^\s*GO\b)|\Z)", re.I)


def apply_alters(text: str, tables: dict, source_id: str):
    """Pick up constraints declared with ALTER TABLE (pagila/sakila pg style)."""
    for m in ALTER_TABLE_RE.finditer(text):
        name = clean_ident(m.group(1))
        body = m.group(2)
        for table in tables.values():
            if table["table"].lower() != name.lower() or table["source_id"] != source_id:
                continue
            pm = re.search(r"ADD\s*\(?\s*(?:CONSTRAINT\s+\S+\s+)?PRIMARY\s+KEY(?:\s+(?:NON)?CLUSTERED)?\s*\(([^)]*)\)", body, re.I)
            if pm and not table["primary_key"]:
                table["primary_key"] = [clean_ident(c) for c in pm.group(1).split(",") if c.strip()]
            um = re.search(r"ADD\s*\(?\s*(?:CONSTRAINT\s+\S+\s+)?UNIQUE\s*(?:KEY)?\s*\(([^)]*)\)", body, re.I)
            if um:
                cols = [clean_ident(c) for c in um.group(1).split(",") if c.strip()]
                if cols not in table["unique_keys"]:
                    table["unique_keys"].append(cols)
            break


ATTACH_RE = re.compile(r"ATTACH\s+PARTITION\s+([^\s]+)", re.I)


def partition_children(texts):
    children = set()
    for text in texts:
        for m in ATTACH_RE.finditer(text):
            children.add(clean_ident(m.group(1)).lower())
    return children


def main():
    sources_path = HERE / "sources.json"
    sources = []
    if sources_path.exists():
        sources = json.loads(sources_path.read_text())
    by_file = {s["file"]: s for s in sources if "file" in s}
    tables = []
    seen = set()
    parse_paths = sorted(list(DDL_DIR.glob("*/*")) + list(DDL_DIR.glob("chinook_pg.sql")))
    for path in parse_paths:
        if path.suffix not in (".sql", ".php", ".ddl"):
            continue
        text = path.read_text(errors="ignore")
        if path.suffix == ".php":
            text = strip_php_noise(text)
        text = strip_sql_comments(text)
        meta = {}
        if (path.parent / "SOURCE.json").exists():
            meta = json.loads((path.parent / "SOURCE.json").read_text())
        else:
            meta = by_file.get(path.name, {"id": path.stem, "dialect": "unknown"})
        aliases = type_aliases(text)
        dialect = meta.get("dialect", "unknown")
        count = 0
        for head, body in find_create_tables(text):
            name = clean_ident(head.split()[0]) if head else "unknown"
            if not name or name.upper() in ("TO", "IF"):
                continue
            columns, pk, uniques, indexes, extra = parse_body(body)
            if not columns:
                continue
            key = (meta.get("id", path.stem), name)
            if key in seen:
                continue
            seen.add(key)
            for col in columns:
                col["family"] = type_family(col["sql_type"])
            resolve_aliases(columns, aliases)
            tables.append({
                "source_id": meta.get("id", path.stem),
                "dialect": dialect,
                "project": meta.get("project", path.stem),
                "license": meta.get("license", "unknown"),
                "url": meta.get("url", ""),
                "table": name,
                "columns": columns,
                "primary_key": pk,
                "unique_keys": uniques,
                "indexes": indexes,
                "extra": extra,
            })
            count += 1
        print(f"{path.name:26s} tables={count}", file=sys.stderr)
    texts = []
    # Flink CDC test-resource DDLs (Apache-2.0): one JSON list of CREATE TABLE
    # statements harvested from flink-cdc / flink-cdc-connectors by v4-1.
    flink_path = DDL_DIR / "flinkcdc_candidates.json"
    if flink_path.exists():
        flink = json.loads(flink_path.read_text())
        for cand in flink.get("tables", []):
            stem = Path(cand["source_path"]).stem
            repo_short = "connectors" if cand["repo"].endswith("connectors") else "cdc"
            source_id = f"flinkcdc_{cand['dialect']}_{repo_short}_{stem}"
            aliases = {}
            meta = {
                "id": source_id,
                "dialect": cand["dialect"],
                "project": f"Flink CDC test resources ({cand['repo']})",
                "license": cand.get("license", "Apache-2.0"),
                "url": f"https://github.com/apache/{cand['repo']}@{cand['repo_commit']}/{cand['source_path']}",
            }
            count = 0
            for head, body in find_create_tables(cand["create_table_sql"]):
                name = clean_ident(head.split()[0]) if head else "unknown"
                columns, pk, uniques, indexes, extra = parse_body(body)
                if not columns:
                    continue
                key = (source_id, name)
                if key in seen:
                    continue
                seen.add(key)
                for col in columns:
                    col["family"] = type_family(col["sql_type"])
                resolve_aliases(columns, aliases)
                tables.append({
                    "source_id": source_id,
                    "dialect": meta["dialect"],
                    "project": meta["project"],
                    "license": meta["license"],
                    "url": meta["url"],
                    "table": name,
                    "columns": columns,
                    "primary_key": pk,
                    "unique_keys": uniques,
                    "indexes": indexes,
                    "extra": extra,
                })
                count += 1
            if count:
                print(f"flinkcdc {cand['dialect']:9s} {stem:34s} tables={count}", file=sys.stderr)
    paths = sorted(list(DDL_DIR.glob("*/*")) + list(DDL_DIR.glob("chinook_pg.sql")))
    for path in paths:
        if path.suffix not in (".sql", ".php", ".ddl"):
            continue
        text = path.read_text(errors="ignore")
        if path.suffix == ".php":
            text = strip_php_noise(text)
        text = strip_sql_comments(text)
        texts.append(text)
        meta = {}
        if (path.parent / "SOURCE.json").exists():
            meta = json.loads((path.parent / "SOURCE.json").read_text())
        apply_alters(text, {(t["source_id"], t["table"]): t for t in tables}, meta.get("id", path.parent.name if path.parent != DDL_DIR else path.stem))
    children = partition_children(texts)
    tables = [t for t in tables if not (t["table"].lower() in children and any(o["table"].lower() == t["table"].lower().rsplit("_p", 1)[0] for o in tables))]
    # Fold T-SQL / Oracle identifiers to lower case so case_ids, DDL and the
    # shared comparison query agree across the source dialect and TiDB.
    for table in tables:
        if table["dialect"] not in ("mssql", "oracle"):
            continue
        renamed = {c["name"]: c["name"].lower() for c in table["columns"]}
        table["table"] = table["table"].lower()
        for col in table["columns"]:
            col["name"] = col["name"].lower()
        table["primary_key"] = [renamed.get(p, p.lower()) for p in table["primary_key"]]
        table["unique_keys"] = [[renamed.get(c, c.lower()) for c in k] for k in table["unique_keys"]]
        table["indexes"] = [[renamed.get(c, c.lower()) for c in k] for k in table["indexes"]]
    out = HERE / "schemas.json"
    out.write_text(json.dumps({"tables": tables}, indent=2) + "\n")
    fams = {}
    for t in tables:
        for c in t["columns"]:
            fams[c["family"]] = fams.get(c["family"], 0) + 1
    print(f"wrote {out}: {len(tables)} tables, {sum(len(t['columns']) for t in tables)} columns, families={fams}")


if __name__ == "__main__":
    main()
