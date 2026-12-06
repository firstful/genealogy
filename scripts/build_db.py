#!/usr/bin/env python3
"""Build genealogy.sqlite from data/seed.json. Idempotent. Used at build time and by cron."""
import json, sqlite3, os, sys, hashlib, datetime

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SEED = os.environ.get("SEED_PATH", os.path.join(ROOT, "data", "seed.json"))
DB = os.environ.get("DB_PATH", os.path.join(ROOT, "data", "genealogy.sqlite"))

SCHEMA = """
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;
CREATE TABLE IF NOT EXISTS people (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    given_name TEXT,
    middle_name TEXT,
    family_name TEXT,
    birth_year INTEGER,
    birth_place TEXT,
    death_year INTEGER,
    death_place TEXT,
    gender TEXT,
    bio TEXT,
    generation INTEGER, -- 0=root, 1=parents, 2=grandparents...
    living INTEGER DEFAULT 0,
    updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS relationships (
    id TEXT PRIMARY KEY,
    parent_id TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
    child_id TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
    relation_type TEXT NOT NULL DEFAULT 'parent', -- parent, spouse
    source TEXT,
    UNIQUE(parent_id, child_id, relation_type)
);
CREATE TABLE IF NOT EXISTS sources (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    person_id TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
    citation TEXT NOT NULL,
    url TEXT,
    accessed_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_rel_parent ON relationships(parent_id);
CREATE INDEX IF NOT EXISTS idx_rel_child ON relationships(child_id);
CREATE INDEX IF NOT EXISTS idx_sources_person ON sources(person_id);
CREATE TABLE IF NOT EXISTS meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
"""

def rid(*parts):
    return hashlib.sha1("|".join(str(p) for p in parts).encode()).hexdigest()[:16]

def main():
    with open(SEED) as f:
        seed = json.load(f)
    os.makedirs(os.path.dirname(DB), exist_ok=True)
    # Build into temp file then atomically replace
    tmp = DB + ".tmp"
    if os.path.exists(tmp):
        os.remove(tmp)
    conn = sqlite3.connect(tmp)
    conn.executescript(SCHEMA)
    now = datetime.datetime.utcnow().strftime("%Y-%m-%dT%H:%M:%SZ")
    for p in seed.get("people", []):
        conn.execute("""
            INSERT INTO people (id,name,given_name,middle_name,family_name,birth_year,birth_place,death_year,death_place,gender,bio,generation,living,updated_at)
            VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
            ON CONFLICT(id) DO UPDATE SET
              name=excluded.name, given_name=excluded.given_name, middle_name=excluded.middle_name,
              family_name=excluded.family_name, birth_year=excluded.birth_year, birth_place=excluded.birth_place,
              death_year=excluded.death_year, death_place=excluded.death_place,
              gender=excluded.gender, bio=excluded.bio, generation=excluded.generation,
              living=excluded.living, updated_at=excluded.updated_at
        """, (
            p["id"], p["name"], p.get("given_name"), p.get("middle_name"), p.get("family_name"),
            p.get("birth_year"), p.get("birth_place"), p.get("death_year"), p.get("death_place"),
            p.get("gender"), p.get("bio"), p.get("generation"), 1 if p.get("living") else 0, now
        ))
        conn.execute("DELETE FROM sources WHERE person_id=?", (p["id"],))
        for s in p.get("sources", []):
            if isinstance(s, str):
                conn.execute("INSERT INTO sources (person_id,citation,accessed_at) VALUES (?,?,?)", (p["id"], s, now))
            else:
                conn.execute("INSERT INTO sources (person_id,citation,url,accessed_at) VALUES (?,?,?,?)",
                             (p["id"], s.get("citation",""), s.get("url"), now))
    for r in seed.get("relationships", []):
        rel_id = r.get("id") or rid(r["parent_id"], r["child_id"], r.get("relation_type","parent"))
        conn.execute("""
            INSERT INTO relationships (id,parent_id,child_id,relation_type,source)
            VALUES (?,?,?,?,?)
            ON CONFLICT(parent_id,child_id,relation_type) DO UPDATE SET source=excluded.source
        """, (rel_id, r["parent_id"], r["child_id"], r.get("relation_type","parent"), r.get("source")))
    meta = seed.get("meta", {})
    conn.execute("INSERT INTO meta(key,value) VALUES('built_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", (now,))
    conn.execute("INSERT INTO meta(key,value) VALUES('seed_updated_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", (str(meta.get("updated_at","")),))
    conn.execute("INSERT INTO meta(key,value) VALUES('project',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", (str(meta.get("project","Sutliff Family Genealogy")),))
    conn.execute("INSERT INTO meta(key,value) VALUES('root_person_id',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", (str(meta.get("root_person_id","")),))
    conn.execute("INSERT INTO meta(key,value) VALUES('person_count',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", (str(conn.execute("SELECT COUNT(*) FROM people").fetchone()[0]),))
    conn.execute("INSERT INTO meta(key,value) VALUES('relationship_count',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", (str(conn.execute("SELECT COUNT(*) FROM relationships").fetchone()[0]),))
    conn.commit()
    fk = conn.execute("PRAGMA foreign_key_check").fetchall()
    if fk:
        print("FK violations:", fk, file=sys.stderr)
        sys.exit(1)
    counts = dict(conn.execute("SELECT key,value FROM meta").fetchall())
    conn.close()
    os.replace(tmp, DB)
    print(json.dumps({"ok": True, "db": DB, **{k: counts[k] for k in ("person_count","relationship_count","built_at","root_person_id")}}))

if __name__ == "__main__":
    main()
