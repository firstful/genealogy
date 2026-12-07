package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	seedpkg "gitea.ffilt.us/reeds/genealogy/internal/seed"

	_ "modernc.org/sqlite"
)

type SeedFile struct {
	Meta          map[string]string `json:"meta"`
	People        []SeedPerson      `json:"people"`
	Relationships []SeedRel         `json:"relationships"`
	Events        []SeedEvent       `json:"events"`
}

type SeedPerson struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	GivenName  string       `json:"given_name"`
	MiddleName string       `json:"middle_name"`
	FamilyName string       `json:"family_name"`
	MaidenName string       `json:"maiden_name"`
	Nickname   string       `json:"nickname"`
	Suffix     string       `json:"suffix"`
	BirthYear  *int         `json:"birth_year"`
	BirthDate  string       `json:"birth_date"`
	BirthPlace string       `json:"birth_place"`
	DeathYear  *int         `json:"death_year"`
	DeathDate  string       `json:"death_date"`
	DeathPlace string       `json:"death_place"`
	Gender     string       `json:"gender"`
	Bio        string       `json:"bio"`
	Generation *int         `json:"generation"`
	Living     *bool        `json:"living"`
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

type SeedEvent struct {
	ID         string          `json:"id"`
	PersonID   string          `json:"person_id"`
	PersonIDs  []string        `json:"person_ids"`
	Type       string          `json:"type"`
	Label      string          `json:"label"`
	Date       string          `json:"date"`       // exact ISO partial: YYYY, YYYY-MM, YYYY-MM-DD
	DateStart  string          `json:"date_start"` // range start
	DateEnd    string          `json:"date_end"`   // range end
	Precision  string          `json:"precision"`  // exact|day|month|year|range|before|after|between|approx|unknown
	Status     string          `json:"status"`     // primary|alternate|disputed|retracted (default primary)
	Confidence string          `json:"confidence"` // confirmed|high|medium|low|unconfirmed|unknown
	Relative   []EventRelative `json:"relative"`   // relative constraints (before/after other events)
	Place      string          `json:"place"`
	Notes      string          `json:"notes"`
	Sources    []SeedSource    `json:"sources"`
	SortDate   string          `json:"sort_date"` // optional normalized sort key
}

// EventRelative is defined in main.go (same package).

const buildSchema = `
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;
CREATE TABLE IF NOT EXISTS people (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    given_name TEXT,
    middle_name TEXT,
    family_name TEXT,
    maiden_name TEXT,
    nickname TEXT,
    suffix TEXT,
    birth_year INTEGER,
    birth_date TEXT,
    birth_place TEXT,
    death_year INTEGER,
    death_date TEXT,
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
CREATE TABLE IF NOT EXISTS life_events (
    id TEXT PRIMARY KEY,
    person_id TEXT REFERENCES people(id) ON DELETE CASCADE,
    type TEXT NOT NULL,
    label TEXT,
    date TEXT,
    date_start TEXT,
    date_end TEXT,
    precision TEXT,
    status TEXT DEFAULT 'primary',
    confidence TEXT,
    place TEXT,
    notes TEXT,
    sort_date TEXT,
    created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS event_participants (
    event_id TEXT NOT NULL REFERENCES life_events(id) ON DELETE CASCADE,
    person_id TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
    role TEXT,
    PRIMARY KEY(event_id, person_id, role)
);
CREATE TABLE IF NOT EXISTS event_relatives (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id TEXT NOT NULL REFERENCES life_events(id) ON DELETE CASCADE,
    relation TEXT NOT NULL,
    event_ref TEXT,
    notes TEXT
);
CREATE TABLE IF NOT EXISTS event_sources (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id TEXT NOT NULL REFERENCES life_events(id) ON DELETE CASCADE,
    citation TEXT NOT NULL,
    url TEXT
);
CREATE INDEX IF NOT EXISTS idx_rel_parent ON relationships(parent_id);
CREATE INDEX IF NOT EXISTS idx_rel_child ON relationships(child_id);
CREATE INDEX IF NOT EXISTS idx_sources_person ON sources(person_id);
CREATE INDEX IF NOT EXISTS idx_events_person ON life_events(person_id);
CREATE INDEX IF NOT EXISTS idx_event_participants_person ON event_participants(person_id);
CREATE INDEX IF NOT EXISTS idx_event_relatives_event ON event_relatives(event_id);
CREATE TABLE IF NOT EXISTS meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
`

func runBuild(seedPath, dbPath string) error {
	// seedPath is a YAML data directory (people/, events/, relationships.yaml, meta.yaml).
	// A legacy seed.json file is still accepted so older checkouts keep building.
	var seed SeedFile
	if fi, err := os.Stat(seedPath); err == nil && fi.IsDir() {
		loaded, err := seedpkg.Load(seedPath)
		if err != nil {
			return fmt.Errorf("load yaml: %w", err)
		}
		if errs := seedpkg.Validate(loaded); len(errs) > 0 {
			return fmt.Errorf("seed validation failed (%d problems):\n  %s", len(errs), strings.Join(errs, "\n  "))
		}
		seed = fromPkg(loaded)
	} else {
		b, err := os.ReadFile(seedPath)
		if err != nil {
			return fmt.Errorf("read seed: %w", err)
		}
		if err := json.Unmarshal(b, &seed); err != nil {
			return fmt.Errorf("parse seed: %w", err)
		}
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

	personStmt, err := tx.Prepare(`INSERT INTO people
		(id,name,given_name,middle_name,family_name,maiden_name,nickname,suffix,birth_year,birth_date,birth_place,death_year,death_date,death_place,gender,bio,generation,living,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("prepare person: %w", err)
	}
	defer personStmt.Close()
	srcStmt, err := tx.Prepare(`INSERT INTO sources (person_id,citation,url,accessed_at) VALUES (?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("prepare source: %w", err)
	}
	defer srcStmt.Close()

	for _, p := range seed.People {
		living := 0
		if p.Living != nil && *p.Living {
			living = 1
		}
		if _, err := personStmt.Exec(p.ID, p.Name, nz(p.GivenName), nz(p.MiddleName), nz(p.FamilyName), nz(p.MaidenName), nz(p.Nickname), nz(p.Suffix),
			p.BirthYear, nz(p.BirthDate), nz(p.BirthPlace), p.DeathYear, nz(p.DeathDate), nz(p.DeathPlace), nz(p.Gender), nz(p.Bio), p.Generation, living, now); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("insert person %s: %w", p.ID, err)
		}
		for _, s := range p.Sources {
			if s.Citation == "" {
				continue
			}
			if _, err := srcStmt.Exec(p.ID, s.Citation, nz(s.URL), now); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert source %s: %w", p.ID, err)
			}
		}
	}

	relStmt, err := tx.Prepare(`INSERT OR IGNORE INTO relationships (id,parent_id,child_id,relation_type,source) VALUES (?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("prepare rel: %w", err)
	}
	defer relStmt.Close()
	for i, r := range seed.Relationships {
		id := r.ID
		if id == "" {
			id = fmt.Sprintf("rel-%d-%s-%s-%s", i+1, r.ParentID, r.ChildID, r.RelationType)
		}
		if _, err := relStmt.Exec(id, r.ParentID, r.ChildID, def(r.RelationType, "parent"), nz(r.Source)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("insert rel %s: %w", id, err)
		}
	}

	evStmt, err := tx.Prepare(`INSERT INTO life_events (id,person_id,type,label,date,date_start,date_end,precision,status,confidence,place,notes,sort_date,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("prepare event: %w", err)
	}
	defer evStmt.Close()
	partStmt, err := tx.Prepare(`INSERT OR IGNORE INTO event_participants (event_id,person_id,role) VALUES (?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("prepare event participant: %w", err)
	}
	defer partStmt.Close()
	evRelStmt, err := tx.Prepare(`INSERT INTO event_relatives (event_id,relation,event_ref,notes) VALUES (?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("prepare event relative: %w", err)
	}
	defer evRelStmt.Close()
	evSrcStmt, err := tx.Prepare(`INSERT INTO event_sources (event_id,citation,url) VALUES (?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("prepare event source: %w", err)
	}
	defer evSrcStmt.Close()

	for i, e := range seed.Events {
		id := e.ID
		if id == "" {
			id = fmt.Sprintf("evt-%d-%s", i+1, e.Type)
		}
		precision := def(e.Precision, inferPrecision(e))
		sortDate := e.SortDate
		if sortDate == "" {
			sortDate = firstNonEmpty(e.Date, e.DateStart, e.DateEnd)
		}
		if _, err := evStmt.Exec(id, nilIfEmpty(e.PersonID), def(e.Type, "other"), nz(e.Label), nz(e.Date), nz(e.DateStart), nz(e.DateEnd), nz(precision), def(e.Status, "primary"), nz(e.Confidence), nz(e.Place), nz(e.Notes), nz(sortDate), now); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("insert event %s: %w", id, err)
		}
		seen := map[string]bool{}
		addParticipant := func(pid, role string) error {
			if pid == "" {
				return nil
			}
			k := pid + "\x00" + role
			if seen[k] {
				return nil
			}
			seen[k] = true
			_, err := partStmt.Exec(id, pid, role)
			return err
		}
		if err := addParticipant(e.PersonID, "primary"); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("insert event participant %s: %w", id, err)
		}
		for _, pid := range e.PersonIDs {
			if err := addParticipant(pid, "participant"); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert event participant %s: %w", id, err)
			}
		}
		for _, rel := range e.Relative {
			if rel.Relation == "" && rel.EventRef == "" && rel.Notes == "" {
				continue
			}
			if _, err := evRelStmt.Exec(id, def(rel.Relation, "related"), nz(rel.EventRef), nz(rel.Notes)); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert event relative %s: %w", id, err)
			}
		}
		for _, s := range e.Sources {
			if s.Citation == "" {
				continue
			}
			if _, err := evSrcStmt.Exec(id, s.Citation, nz(s.URL)); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("insert event source %s: %w", id, err)
			}
		}
	}

	for k, v := range seed.Meta {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO meta (key,value) VALUES (?,?)`, k, v); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("insert meta %s: %w", k, err)
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta (key,value) VALUES (?,?)`, "built_at", now); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("insert meta built_at: %w", err)
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta (key,value) VALUES (?,?)`, "seed_path", seedPath); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("insert meta seed_path: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("close tmp db: %w", err)
	}
	if err := os.Rename(tmp, dbPath); err != nil {
		return fmt.Errorf("rename db: %w", err)
	}
	// best-effort chmod so container/user can read
	_ = os.Chmod(dbPath, 0o644)
	fmt.Printf("{\"ok\":true,\"db\":%q,\"person_count\":%d,\"relationship_count\":%d,\"event_count\":%d,\"built_at\":%q}\n", dbPath, len(seed.People), len(seed.Relationships), len(seed.Events), now)
	return nil
}

func nz(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func def(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func inferPrecision(e SeedEvent) string {
	if e.Date != "" {
		switch len(e.Date) {
		case 4:
			return "year"
		case 7:
			return "month"
		case 10:
			return "day"
		default:
			return "exact"
		}
	}
	if e.DateStart != "" || e.DateEnd != "" {
		return "range"
	}
	if len(e.Relative) > 0 {
		return "relative"
	}
	return "unknown"
}

// fromPkg converts the validated YAML seed into the build's SeedFile shape.
func fromPkg(in *seedpkg.Seed) SeedFile {
	out := SeedFile{Meta: in.Meta}
	for _, p := range in.People {
		sp := SeedPerson{ID: p.ID, Name: p.Name, GivenName: p.GivenName, MiddleName: p.MiddleName, FamilyName: p.FamilyName,
			MaidenName: p.MaidenName, Nickname: p.Nickname, Suffix: p.Suffix, BirthYear: p.BirthYear, BirthDate: p.BirthDate,
			BirthPlace: p.BirthPlace, DeathYear: p.DeathYear, DeathDate: p.DeathDate, DeathPlace: p.DeathPlace, Gender: p.Gender,
			Bio: p.Bio, Generation: p.Generation, Living: p.Living}
		for _, s := range p.Sources {
			sp.Sources = append(sp.Sources, SeedSource{Citation: s.Citation, URL: s.URL})
		}
		out.People = append(out.People, sp)
	}
	for _, r := range in.Relationships {
		out.Relationships = append(out.Relationships, SeedRel{ID: r.ID, ParentID: r.ParentID, ChildID: r.ChildID, RelationType: r.RelationType, Source: r.Source})
	}
	for _, e := range in.Events {
		se := SeedEvent{ID: e.ID, PersonID: e.PersonID, PersonIDs: e.PersonIDs, Type: e.Type, Label: e.Label, Date: e.Date,
			DateStart: e.DateStart, DateEnd: e.DateEnd, Precision: e.Precision, Status: e.Status, Confidence: e.Confidence,
			Place: e.Place, Notes: e.Notes, SortDate: e.SortDate}
		for _, r := range e.Relative {
			se.Relative = append(se.Relative, EventRelative{Relation: r.Relation, EventRef: r.EventRef, Notes: r.Notes})
		}
		for _, s := range e.Sources {
			se.Sources = append(se.Sources, SeedSource{Citation: s.Citation, URL: s.URL})
		}
		out.Events = append(out.Events, se)
	}
	return out
}
