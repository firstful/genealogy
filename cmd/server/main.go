package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Person struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	GivenName  string   `json:"given_name,omitempty"`
	MiddleName string   `json:"middle_name,omitempty"`
	FamilyName string   `json:"family_name,omitempty"`
	MaidenName string   `json:"maiden_name,omitempty"`
	Nickname   string   `json:"nickname,omitempty"`
	Suffix     string   `json:"suffix,omitempty"`
	BirthYear  *int     `json:"birth_year,omitempty"`
	BirthDate  string   `json:"birth_date,omitempty"`
	BirthPlace string   `json:"birth_place,omitempty"`
	DeathYear  *int     `json:"death_year,omitempty"`
	DeathDate  string   `json:"death_date,omitempty"`
	DeathPlace string   `json:"death_place,omitempty"`
	Gender     string   `json:"gender,omitempty"`
	Generation *int     `json:"generation,omitempty"`
	Bio        string   `json:"bio,omitempty"`
	Living     bool     `json:"living"`
	Sources    []Source `json:"sources,omitempty"`
}

type Source struct {
	Citation   string `json:"citation"`
	URL        string `json:"url,omitempty"`
	AccessedAt string `json:"accessed_at,omitempty"`
}

type Relationship struct {
	ID           string `json:"id"`
	ParentID     string `json:"parent_id"`
	ChildID      string `json:"child_id"`
	RelationType string `json:"relation_type"`
	Source       string `json:"source,omitempty"`
}

type EventRelative struct {
	Relation string `json:"relation,omitempty"`
	EventRef string `json:"event_ref,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

type LifeEvent struct {
	ID         string          `json:"id"`
	PersonID   string          `json:"person_id,omitempty"`
	PersonIDs  []string        `json:"person_ids,omitempty"`
	Type       string          `json:"type"`
	Label      string          `json:"label,omitempty"`
	Date       string          `json:"date,omitempty"`
	DateStart  string          `json:"date_start,omitempty"`
	DateEnd    string          `json:"date_end,omitempty"`
	Precision  string          `json:"precision,omitempty"`
	Status     string          `json:"status,omitempty"`     // primary|alternate|disputed|retracted
	Confidence string          `json:"confidence,omitempty"` // confirmed|high|medium|low|unconfirmed|unknown
	Place      string          `json:"place,omitempty"`
	Notes      string          `json:"notes,omitempty"`
	SortDate   string          `json:"sort_date,omitempty"`
	Relative   []EventRelative `json:"relative,omitempty"`
	Sources    []Source        `json:"sources,omitempty"`
}

type TreeResponse struct {
	Meta          map[string]string `json:"meta"`
	People        []Person          `json:"people"`
	Relationships []Relationship    `json:"relationships"`
	Events        []LifeEvent       `json:"events"`
	GeneratedAt   string            `json:"generated_at"`
}

type Server struct {
	dbPath string
	webDir string
}

func main() {
	// Subcommand: build
	if len(os.Args) > 1 && os.Args[1] == "build" {
		fs := flag.NewFlagSet("build", flag.ExitOnError)
		seed := fs.String("seed", env("SEED_PATH", "/app/data"), "path to the YAML data directory (or a legacy seed.json)")
		db := fs.String("db", env("DB_PATH", "/data/genealogy.sqlite"), "output sqlite path")
		_ = fs.Parse(os.Args[2:])
		if err := runBuild(*seed, *db); err != nil {
			log.Fatal(err)
		}
		return
	}

	dbPath := env("DB_PATH", "/data/genealogy.sqlite")
	webDir := env("WEB_DIR", "/app/web")
	addr := env("LISTEN_ADDR", ":8080")

	s := &Server{dbPath: dbPath, webDir: webDir}

	// Bootstrap DB if missing (first boot with empty PVC). CronJob handles ongoing rebuilds.
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		seedPath := env("SEED_PATH", "/app/data/seed.json")
		log.Printf("db missing at %s; building from %s", dbPath, seedPath)
		if err := runBuild(seedPath, dbPath); err != nil {
			log.Printf("startup build failed (cron will retry): %v", err)
		} else {
			log.Printf("startup build complete: %s", dbPath)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/api/tree", s.handleTree)
	mux.HandleFunc("/api/person/", s.handlePerson)
	mux.Handle("/", spaHandler(webDir))

	srv := &http.Server{
		Addr:              addr,
		Handler:           logRequests(securityHeaders(mux)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("genealogy server listening on %s db=%s web=%s", addr, dbPath, webDir)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src https://fonts.gstatic.com; img-src 'self' data:; script-src 'self'; connect-src 'self'; frame-ancestors 'self'")
		next.ServeHTTP(w, r)
	})
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		log.Printf("%s %s %d %s", r.Method, r.URL.Path, sw.status, time.Since(start).Truncate(time.Millisecond))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (s *Server) openDB() (*sql.DB, error) {
	dsn := "file:" + s.dbPath + "?mode=ro&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	return sql.Open("sqlite", dsn)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	status := "ok"
	dbStatus := "ok"
	var personCount int
	db, err := s.openDB()
	if err != nil {
		dbStatus = "open_error"
		status = "degraded"
	} else {
		defer db.Close()
		if err := db.QueryRow("SELECT COUNT(*) FROM people").Scan(&personCount); err != nil {
			dbStatus = "query_error"
			status = "degraded"
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":       status,
		"db":           dbStatus,
		"person_count": personCount,
		"db_path":      s.dbPath,
		"time":         time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	db, err := s.openDB()
	if err != nil {
		httpError(w, http.StatusServiceUnavailable, "database not available")
		return
	}
	defer db.Close()

	resp := TreeResponse{
		Meta:          map[string]string{},
		People:        []Person{},
		Relationships: []Relationship{},
		Events:        []LifeEvent{},
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
	}

	rows, err := db.Query(`SELECT key, value FROM meta`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err == nil {
				resp.Meta[k] = v
			}
		}
	}

	pRows, err := db.Query(`SELECT id, name, COALESCE(given_name,''), COALESCE(middle_name,''), COALESCE(family_name,''),
		COALESCE(maiden_name,''), COALESCE(nickname,''), COALESCE(suffix,''),
		birth_year, COALESCE(birth_date,''), COALESCE(birth_place,''), death_year, COALESCE(death_date,''), COALESCE(death_place,''),
		COALESCE(gender,''), generation, COALESCE(bio,''), COALESCE(living,0)
		FROM people ORDER BY generation ASC, birth_year ASC, name ASC`)
	if err != nil {
		httpError(w, http.StatusInternalServerError, "query people: "+err.Error())
		return
	}
	defer pRows.Close()
	for pRows.Next() {
		var p Person
		var birthYear, deathYear, generation sql.NullInt64
		var livingInt int
		if err := pRows.Scan(&p.ID, &p.Name, &p.GivenName, &p.MiddleName, &p.FamilyName, &p.MaidenName, &p.Nickname, &p.Suffix,
			&birthYear, &p.BirthDate, &p.BirthPlace, &deathYear, &p.DeathDate, &p.DeathPlace, &p.Gender, &generation, &p.Bio, &livingInt); err != nil {
			httpError(w, http.StatusInternalServerError, "scan person: "+err.Error())
			return
		}
		if birthYear.Valid {
			v := int(birthYear.Int64)
			p.BirthYear = &v
		}
		if deathYear.Valid {
			v := int(deathYear.Int64)
			p.DeathYear = &v
		}
		if generation.Valid {
			v := int(generation.Int64)
			p.Generation = &v
		}
		p.Living = livingInt != 0
		p.Sources = []Source{}
		resp.People = append(resp.People, p)
	}
	if err := pRows.Err(); err != nil {
		httpError(w, http.StatusInternalServerError, "iterate people: "+err.Error())
		return
	}

	// Attach sources
	srcRows, err := db.Query(`SELECT person_id, citation, COALESCE(url,''), COALESCE(accessed_at,'') FROM sources ORDER BY id`)
	if err == nil {
		defer srcRows.Close()
		srcMap := map[string][]Source{}
		for srcRows.Next() {
			var pid string
			var srec Source
			if err := srcRows.Scan(&pid, &srec.Citation, &srec.URL, &srec.AccessedAt); err == nil {
				srcMap[pid] = append(srcMap[pid], srec)
			}
		}
		for i := range resp.People {
			if ss, ok := srcMap[resp.People[i].ID]; ok {
				resp.People[i].Sources = ss
			}
		}
	}

	rRows, err := db.Query(`SELECT id, parent_id, child_id, relation_type, COALESCE(source,'') FROM relationships ORDER BY relation_type, parent_id, child_id`)
	if err != nil {
		httpError(w, http.StatusInternalServerError, "query relationships: "+err.Error())
		return
	}
	defer rRows.Close()
	for rRows.Next() {
		var rel Relationship
		if err := rRows.Scan(&rel.ID, &rel.ParentID, &rel.ChildID, &rel.RelationType, &rel.Source); err != nil {
			httpError(w, http.StatusInternalServerError, "scan relationship: "+err.Error())
			return
		}
		resp.Relationships = append(resp.Relationships, rel)
	}

	resp.Events = loadEvents(db)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(resp)
}

func (s *Server) handlePerson(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/person/")
	id = strings.TrimSpace(id)
	if id == "" {
		httpError(w, http.StatusBadRequest, "missing person id")
		return
	}
	db, err := s.openDB()
	if err != nil {
		httpError(w, http.StatusServiceUnavailable, "database not available")
		return
	}
	defer db.Close()

	var p Person
	var birthYear, deathYear, generation sql.NullInt64
	var livingInt int
	err = db.QueryRow(`SELECT id, name, COALESCE(given_name,''), COALESCE(middle_name,''), COALESCE(family_name,''),
		COALESCE(maiden_name,''), COALESCE(nickname,''), COALESCE(suffix,''),
		birth_year, COALESCE(birth_date,''), COALESCE(birth_place,''), death_year, COALESCE(death_date,''), COALESCE(death_place,''),
		COALESCE(gender,''), generation, COALESCE(bio,''), COALESCE(living,0)
		FROM people WHERE id = ?`, id).Scan(&p.ID, &p.Name, &p.GivenName, &p.MiddleName, &p.FamilyName, &p.MaidenName, &p.Nickname, &p.Suffix,
		&birthYear, &p.BirthDate, &p.BirthPlace, &deathYear, &p.DeathDate, &p.DeathPlace, &p.Gender, &generation, &p.Bio, &livingInt)
	if err == sql.ErrNoRows {
		httpError(w, http.StatusNotFound, "person not found")
		return
	}
	if err != nil {
		httpError(w, http.StatusInternalServerError, "query person: "+err.Error())
		return
	}
	if birthYear.Valid {
		v := int(birthYear.Int64)
		p.BirthYear = &v
	}
	if deathYear.Valid {
		v := int(deathYear.Int64)
		p.DeathYear = &v
	}
	if generation.Valid {
		v := int(generation.Int64)
		p.Generation = &v
	}
	p.Living = livingInt != 0
	p.Sources = []Source{}
	srcRows, err := db.Query(`SELECT citation, COALESCE(url,''), COALESCE(accessed_at,'') FROM sources WHERE person_id = ? ORDER BY id`, id)
	if err == nil {
		defer srcRows.Close()
		for srcRows.Next() {
			var srec Source
			if err := srcRows.Scan(&srec.Citation, &srec.URL, &srec.AccessedAt); err == nil {
				p.Sources = append(p.Sources, srec)
			}
		}
	}

	// include events for this person
	events := loadEventsForPerson(db, id)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"person": p, "events": events})
}

func loadEvents(db *sql.DB) []LifeEvent {
	rows, err := db.Query(`SELECT id, COALESCE(person_id,''), type, COALESCE(label,''), COALESCE(date,''), COALESCE(date_start,''), COALESCE(date_end,''), COALESCE(precision,''), COALESCE(status,''), COALESCE(confidence,''), COALESCE(place,''), COALESCE(notes,''), COALESCE(sort_date,'')
		FROM life_events ORDER BY COALESCE(sort_date,date,date_start,'9999-99-99'), id`)
	if err != nil {
		return []LifeEvent{}
	}
	defer rows.Close()
	out := []LifeEvent{}
	index := map[string]int{}
	for rows.Next() {
		var e LifeEvent
		if err := rows.Scan(&e.ID, &e.PersonID, &e.Type, &e.Label, &e.Date, &e.DateStart, &e.DateEnd, &e.Precision, &e.Status, &e.Confidence, &e.Place, &e.Notes, &e.SortDate); err != nil {
			continue
		}
		e.PersonIDs = []string{}
		e.Relative = []EventRelative{}
		e.Sources = []Source{}
		index[e.ID] = len(out)
		out = append(out, e)
	}
	attachEventDetails(db, out, index)
	return out
}

func loadEventsForPerson(db *sql.DB, personID string) []LifeEvent {
	rows, err := db.Query(`SELECT DISTINCT e.id, COALESCE(e.person_id,''), e.type, COALESCE(e.label,''), COALESCE(e.date,''), COALESCE(e.date_start,''), COALESCE(e.date_end,''), COALESCE(e.precision,''), COALESCE(e.status,''), COALESCE(e.confidence,''), COALESCE(e.place,''), COALESCE(e.notes,''), COALESCE(e.sort_date,'')
		FROM life_events e
		LEFT JOIN event_participants ep ON ep.event_id = e.id
		WHERE e.person_id = ? OR ep.person_id = ?
		ORDER BY COALESCE(e.sort_date,e.date,e.date_start,'9999-99-99'), e.id`, personID, personID)
	if err != nil {
		return []LifeEvent{}
	}
	defer rows.Close()
	out := []LifeEvent{}
	index := map[string]int{}
	for rows.Next() {
		var e LifeEvent
		if err := rows.Scan(&e.ID, &e.PersonID, &e.Type, &e.Label, &e.Date, &e.DateStart, &e.DateEnd, &e.Precision, &e.Status, &e.Confidence, &e.Place, &e.Notes, &e.SortDate); err != nil {
			continue
		}
		e.PersonIDs = []string{}
		e.Relative = []EventRelative{}
		e.Sources = []Source{}
		index[e.ID] = len(out)
		out = append(out, e)
	}
	attachEventDetails(db, out, index)
	return out
}

func attachEventDetails(db *sql.DB, events []LifeEvent, index map[string]int) {
	if len(events) == 0 {
		return
	}
	pRows, err := db.Query(`SELECT event_id, person_id FROM event_participants ORDER BY event_id, person_id`)
	if err == nil {
		defer pRows.Close()
		for pRows.Next() {
			var eid, pid string
			if err := pRows.Scan(&eid, &pid); err == nil {
				if i, ok := index[eid]; ok {
					events[i].PersonIDs = append(events[i].PersonIDs, pid)
				}
			}
		}
	}
	rRows, err := db.Query(`SELECT event_id, COALESCE(relation,''), COALESCE(event_ref,''), COALESCE(notes,'') FROM event_relatives ORDER BY id`)
	if err == nil {
		defer rRows.Close()
		for rRows.Next() {
			var eid string
			var rel EventRelative
			if err := rRows.Scan(&eid, &rel.Relation, &rel.EventRef, &rel.Notes); err == nil {
				if i, ok := index[eid]; ok {
					events[i].Relative = append(events[i].Relative, rel)
				}
			}
		}
	}
	sRows, err := db.Query(`SELECT event_id, citation, COALESCE(url,'') FROM event_sources ORDER BY id`)
	if err == nil {
		defer sRows.Close()
		for sRows.Next() {
			var eid string
			var s Source
			if err := sRows.Scan(&eid, &s.Citation, &s.URL); err == nil {
				if i, ok := index[eid]; ok {
					events[i].Sources = append(events[i].Sources, s)
				}
			}
		}
	}
}

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func spaHandler(webDir string) http.Handler {
	fileServer := http.FileServer(http.Dir(webDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Clean path
		p := r.URL.Path
		if p == "" || p == "/" {
			http.ServeFile(w, r, webDir+"/index.html")
			return
		}
		// Try static file
		clean := strings.TrimPrefix(p, "/")
		full := webDir + "/" + clean
		if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}
		// SPA fallback
		http.ServeFile(w, r, webDir+"/index.html")
	})
}
