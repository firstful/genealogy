package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type SeedFile struct {
	Meta          map[string]string `json:"meta"`
	People        []SeedPerson      `json:"people"`
	Relationships []SeedRel         `json:"relationships"`
}

type SeedPerson struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	GivenName  string       `json:"given_name"`
	MiddleName string       `json:"middle_name"`
	FamilyName string       `json:"family_name"`
	BirthYear  *int         `json:"birth_year"`
	BirthPlace string       `json:"birth_place"`
	DeathYear  *int         `json:"death_year"`
	DeathPlace string       `json:"death_place"`
	Gender     string       `json:"gender"`
	Bio        string       `json:"bio"`
	Generation *int         `json:"generation"`
	Living     bool         `json:"living"`
	Sources    []SeedSource `json:"sources"`
}

type SeedSource struct {
	Citation string `json:"citation"`
	URL      string `json:"url"`
}

type SeedRel struct {
	ID           string `json:"id"`
	ParentID     string `json:"parent_id"`
	ChildID      string `json:"child_id"`
	RelationType string `json:"relation_type"`
	Source       string `json:"source"`
}

const buildSchema = `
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
    generation INTEGER,
    living INTEGER DEFAULT 0,
    updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS relationships (
    id TEXT PRIMARY KEY,
    parent_id TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
    child_id TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
    relation_type TEXT NOT NULL DEFAULT 'parent',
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
`

func runBuild(seedPath, dbPath string) error {
	b, err := os.ReadFile(seedPath)
	if err != nil {
		return fmt.Errorf("read seed: %w", err)
	}
	var seed SeedFile
	if err := json.Unmarshal(b, &seed); err != nil {
		return fmt.Errorf("parse seed: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return fmt.Errorf("mkdir db dir: %w", err)
	}
	tmp := dbPath + ".tmp"
	_ = os.Remove(tmp)
	db, err := sql.Open("sqlite", "file:"+tmp+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return fmt.Errorf("open tmp db: %w", err)
	}
	defer db.Close()

	if _, err := db.Exec(buildSchema); err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	stmtP, err := tx.Prepare(`INSERT INTO people (id,name,given_name,middle_name,family_name,birth_year,birth_place,death_year,death_place,gender,bio,generation,living,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name,given_name=excluded.given_name,middle_name=excluded.middle_name,family_name=excluded.family_name,
			birth_year=excluded.birth_year,birth_place=excluded.birth_place,death_year=excluded.death_year,death_place=excluded.death_place,
			gender=excluded.gender,bio=excluded.bio,generation=excluded.generation,living=excluded.living,updated_at=excluded.updated_at`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("prepare people: %w", err)
	}
	for _, p := range seed.People {
		living := 0
		if p.Living {
			living = 1
		}
		if _, err := stmtP.Exec(p.ID, p.Name, p.GivenName, p.MiddleName, p.FamilyName, p.BirthYear, p.BirthPlace, p.DeathYear, p.DeathPlace, p.Gender, p.Bio, p.Generation, living, now); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("insert person %s: %w", p.ID, err)
		}
		if _, err := tx.Exec(`DELETE FROM sources WHERE person_id=?`, p.ID); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("clear sources %s: %w", p.ID, err)
		}
		for _, s := range p.Sources {
			if _, err := tx.Exec(`INSERT INTO sources (person_id,citation,url,accessed_at) VALUES (?,?,?,?)`, p.ID, s.Citation, s.URL, now); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert source %s: %w", p.ID, err)
			}
		}
	}
	stmtP.Close()

	stmtR, err := tx.Prepare(`INSERT INTO relationships (id,parent_id,child_id,relation_type,source)
		VALUES (?,?,?,?,?)
		ON CONFLICT(parent_id,child_id,relation_type) DO UPDATE SET source=excluded.source`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("prepare rel: %w", err)
	}
	for _, r := range seed.Relationships {
		id := r.ID
		if id == "" {
			id = makeRelID(r.ParentID, r.ChildID, r.RelationType)
		}
		relType := r.RelationType
		if relType == "" {
			relType = "parent"
		}
		if _, err := stmtR.Exec(id, r.ParentID, r.ChildID, relType, r.Source); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("insert rel %s: %w", id, err)
		}
	}
	stmtR.Close()

	meta := seed.Meta
	if meta == nil {
		meta = map[string]string{}
	}
	setMeta := func(k, v string) error {
		_, err := tx.Exec(`INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, v)
		return err
	}
	if err := setMeta("built_at", now); err != nil { _ = tx.Rollback(); return err }
	if err := setMeta("seed_updated_at", meta["updated_at"]); err != nil { _ = tx.Rollback(); return err }
	if err := setMeta("project", valueOr(meta["project"], "Sutliff Family Genealogy")); err != nil { _ = tx.Rollback(); return err }
	if err := setMeta("root_person_id", meta["root_person_id"]); err != nil { _ = tx.Rollback(); return err }
	var pc, rc int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM people`).Scan(&pc); err != nil { _ = tx.Rollback(); return err }
	if err := tx.QueryRow(`SELECT COUNT(*) FROM relationships`).Scan(&rc); err != nil { _ = tx.Rollback(); return err }
	if err := setMeta("person_count", fmt.Sprintf("%d", pc)); err != nil { _ = tx.Rollback(); return err }
	if err := setMeta("relationship_count", fmt.Sprintf("%d", rc)); err != nil { _ = tx.Rollback(); return err }

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	// FK check
	rows, err := db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("fk check: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		return fmt.Errorf("foreign key violations detected")
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("close db: %w", err)
	}
	// Remove stale WAL/SHM from previous DB before swapping in the fresh file.
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	if err := os.Rename(tmp, dbPath); err != nil {
		return fmt.Errorf("rename db: %w", err)
	}
	fmt.Printf("{\"ok\":true,\"db\":%q,\"person_count\":%d,\"relationship_count\":%d,\"built_at\":%q}\n", dbPath, pc, rc, now)
	return nil
}

func makeRelID(parts ...string) string {
	// simple stable hash-like id without crypto import; good enough for deterministic IDs
	h := uint64(1469598103934665603)
	for i, p := range parts {
		if i > 0 {
			h ^= uint64('|')
			h *= 1099511628211
		}
		for j := 0; j < len(p); j++ {
			h ^= uint64(p[j])
			h *= 1099511628211
		}
	}
	return fmt.Sprintf("rel-%016x", h)
}

func valueOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
