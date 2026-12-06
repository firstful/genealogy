package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Person struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	GivenName   string   `json:"given_name,omitempty"`
	MiddleName  string   `json:"middle_name,omitempty"`
	FamilyName  string   `json:"family_name,omitempty"`
	BirthYear   *int     `json:"birth_year,omitempty"`
	BirthPlace  string   `json:"birth_place,omitempty"`
	DeathYear   *int     `json:"death_year,omitempty"`
	DeathPlace  string   `json:"death_place,omitempty"`
	Gender      string   `json:"gender,omitempty"`
	Generation  *int     `json:"generation,omitempty"`
	Bio         string   `json:"bio,omitempty"`
	Living      bool     `json:"living"`
	Sources     []Source `json:"sources,omitempty"`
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

type TreeResponse struct {
	Meta          map[string]string `json:"meta"`
	People        []Person          `json:"people"`
	Relationships []Relationship    `json:"relationships"`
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
		seed := fs.String("seed", env("SEED_PATH", "/app/data/seed.json"), "path to seed.json")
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
		birth_year, COALESCE(birth_place,''), death_year, COALESCE(death_place,''),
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
		if err := pRows.Scan(&p.ID, &p.Name, &p.GivenName, &p.MiddleName, &p.FamilyName,
			&birthYear, &p.BirthPlace, &deathYear, &p.DeathPlace,
			&p.Gender, &generation, &p.Bio, &livingInt); err != nil {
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
		p.Living = livingInt == 1
		p.Sources = loadSources(db, p.ID)
		resp.People = append(resp.People, p)
	}
	if err := pRows.Err(); err != nil {
		httpError(w, http.StatusInternalServerError, "iterate people: "+err.Error())
		return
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

	writeJSON(w, http.StatusOK, resp)
}

func loadSources(db *sql.DB, personID string) []Source {
	rows, err := db.Query(`SELECT citation, COALESCE(url,''), COALESCE(accessed_at,'') FROM sources WHERE person_id=? ORDER BY id`, personID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var src Source
		if err := rows.Scan(&src.Citation, &src.URL, &src.AccessedAt); err == nil {
			out = append(out, src)
		}
	}
	return out
}

func (s *Server) handlePerson(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/person/")
	if id == "" || strings.Contains(id, "/") {
		httpError(w, http.StatusBadRequest, "invalid id")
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
		birth_year, COALESCE(birth_place,''), death_year, COALESCE(death_place,''),
		COALESCE(gender,''), generation, COALESCE(bio,''), COALESCE(living,0)
		FROM people WHERE id=?`, id).Scan(&p.ID, &p.Name, &p.GivenName, &p.MiddleName, &p.FamilyName,
		&birthYear, &p.BirthPlace, &deathYear, &p.DeathPlace, &p.Gender, &generation, &p.Bio, &livingInt)
	if err == sql.ErrNoRows {
		httpError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		httpError(w, http.StatusInternalServerError, "query error")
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
	p.Living = livingInt == 1
	p.Sources = loadSources(db, p.ID)
	writeJSON(w, http.StatusOK, p)
}

func spaHandler(webDir string) http.Handler {
	fileServer := http.FileServer(http.Dir(webDir))
	indexPath := filepath.Join(webDir, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Clean(r.URL.Path)
		if p == "." || p == "/" {
			http.ServeFile(w, r, indexPath)
			return
		}
		full := filepath.Join(webDir, filepath.Clean("/"+p))
		rel, err := filepath.Rel(webDir, full)
		if err != nil || strings.HasPrefix(rel, "..") {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		info, err := os.Stat(full)
		if err == nil && !info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, indexPath)
	})
}

func httpError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
