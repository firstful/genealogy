// Package seed loads the genealogy source-of-record from YAML files and validates it.
//
// Layout (data/):
//
//	people/*.yaml        one file per surname branch, `people:` list
//	relationships.yaml   `relationships:` list (parent/child/spouse links)
//	events/*.yaml        `events:` list (life events; ambiguity via status/confidence)
//	meta.yaml            `meta:` map
package seed

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

type Source struct {
	Citation string `yaml:"citation" json:"citation"`
	URL      string `yaml:"url,omitempty" json:"url,omitempty"`
}

type Person struct {
	ID         string   `yaml:"id" json:"id"`
	Name       string   `yaml:"name" json:"name"`
	GivenName  string   `yaml:"given_name,omitempty" json:"given_name,omitempty"`
	MiddleName string   `yaml:"middle_name,omitempty" json:"middle_name,omitempty"`
	FamilyName string   `yaml:"family_name,omitempty" json:"family_name,omitempty"`
	MaidenName string   `yaml:"maiden_name,omitempty" json:"maiden_name,omitempty"`
	Nickname   string   `yaml:"nickname,omitempty" json:"nickname,omitempty"`
	Suffix     string   `yaml:"suffix,omitempty" json:"suffix,omitempty"`
	BirthYear  *int     `yaml:"birth_year,omitempty" json:"birth_year,omitempty"`
	BirthDate  string   `yaml:"birth_date,omitempty" json:"birth_date,omitempty"`
	BirthPlace string   `yaml:"birth_place,omitempty" json:"birth_place,omitempty"`
	DeathYear  *int     `yaml:"death_year,omitempty" json:"death_year,omitempty"`
	DeathDate  string   `yaml:"death_date,omitempty" json:"death_date,omitempty"`
	DeathPlace string   `yaml:"death_place,omitempty" json:"death_place,omitempty"`
	Gender     string   `yaml:"gender,omitempty" json:"gender,omitempty"`
	Bio        string   `yaml:"bio,omitempty" json:"bio,omitempty"`
	Generation *int     `yaml:"generation,omitempty" json:"generation,omitempty"`
	Living     *bool    `yaml:"living,omitempty" json:"living,omitempty"`
	Sources    []Source `yaml:"sources,omitempty" json:"sources,omitempty"`
}

type Relationship struct {
	ID           string `yaml:"id" json:"id"`
	ParentID     string `yaml:"parent_id" json:"parent_id"`
	ChildID      string `yaml:"child_id" json:"child_id"`
	RelationType string `yaml:"relation_type" json:"relation_type"`
	Source       string `yaml:"source,omitempty" json:"source,omitempty"`
}

type EventRelative struct {
	Relation string `yaml:"relation,omitempty" json:"relation,omitempty"`
	EventRef string `yaml:"event_ref,omitempty" json:"event_ref,omitempty"`
	Notes    string `yaml:"notes,omitempty" json:"notes,omitempty"`
}

type Event struct {
	ID         string          `yaml:"id" json:"id"`
	PersonID   string          `yaml:"person_id,omitempty" json:"person_id,omitempty"`
	PersonIDs  []string        `yaml:"person_ids,omitempty" json:"person_ids,omitempty"`
	Type       string          `yaml:"type" json:"type"`
	Label      string          `yaml:"label,omitempty" json:"label,omitempty"`
	Date       string          `yaml:"date,omitempty" json:"date,omitempty"`
	DateStart  string          `yaml:"date_start,omitempty" json:"date_start,omitempty"`
	DateEnd    string          `yaml:"date_end,omitempty" json:"date_end,omitempty"`
	Precision  string          `yaml:"precision,omitempty" json:"precision,omitempty"`
	Status     string          `yaml:"status,omitempty" json:"status,omitempty"`
	Confidence string          `yaml:"confidence,omitempty" json:"confidence,omitempty"`
	Relative   []EventRelative `yaml:"relative,omitempty" json:"relative,omitempty"`
	Place      string          `yaml:"place,omitempty" json:"place,omitempty"`
	Notes      string          `yaml:"notes,omitempty" json:"notes,omitempty"`
	Sources    []Source        `yaml:"sources,omitempty" json:"sources,omitempty"`
	SortDate   string          `yaml:"sort_date,omitempty" json:"sort_date,omitempty"`
}

type Seed struct {
	Meta          map[string]string `json:"meta"`
	People        []Person          `json:"people"`
	Relationships []Relationship    `json:"relationships"`
	Events        []Event           `json:"events"`
}

type peopleFile struct {
	People []Person `yaml:"people"`
}
type relFile struct {
	Relationships []Relationship `yaml:"relationships"`
}
type eventFile struct {
	Events []Event `yaml:"events"`
}
type metaFile struct {
	Meta map[string]string `yaml:"meta"`
}

// Load reads every YAML file under dir and returns the combined seed.
// Files are read in sorted order so the output is deterministic.
func Load(dir string) (*Seed, error) {
	s := &Seed{Meta: map[string]string{}}

	if err := readYAML(filepath.Join(dir, "meta.yaml"), &metaFile{}, func(v any) {
		s.Meta = v.(*metaFile).Meta
	}); err != nil {
		return nil, err
	}

	for _, f := range globSorted(filepath.Join(dir, "people", "*.yaml")) {
		var pf peopleFile
		if err := readYAMLInto(f, &pf); err != nil {
			return nil, err
		}
		s.People = append(s.People, pf.People...)
	}

	var rf relFile
	if err := readYAMLInto(filepath.Join(dir, "relationships.yaml"), &rf); err != nil {
		return nil, err
	}
	s.Relationships = rf.Relationships

	for _, f := range globSorted(filepath.Join(dir, "events", "*.yaml")) {
		var ef eventFile
		if err := readYAMLInto(f, &ef); err != nil {
			return nil, err
		}
		s.Events = append(s.Events, ef.Events...)
	}
	return s, nil
}

func globSorted(pattern string) []string {
	m, _ := filepath.Glob(pattern)
	sort.Strings(m)
	return m
}

func readYAMLInto(path string, out any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	dec := yaml.NewDecoder(bytesReader(b))
	dec.KnownFields(true) // unknown keys are an error: catches typos in the data
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

// readYAML is a small adapter used for meta.yaml so the caller can pick the target type.
func readYAML(path string, target any, assign func(any)) error {
	if err := readYAMLInto(path, target); err != nil {
		return err
	}
	assign(target)
	return nil
}

// Validate enforces the data rules that CI depends on. It returns every problem found,
// not just the first, so one CI run reports the full list.
func Validate(s *Seed) []string {
	var errs []string
	people := map[string]bool{}
	for _, p := range s.People {
		if p.ID == "" {
			errs = append(errs, "person with empty id")
			continue
		}
		if people[p.ID] {
			errs = append(errs, "duplicate person id: "+p.ID)
		}
		people[p.ID] = true
		if p.Name == "" {
			errs = append(errs, "person has no name: "+p.ID)
		}
		if len(p.Sources) == 0 {
			errs = append(errs, "person has no source citation: "+p.ID)
		}
	}
	for _, r := range s.Relationships {
		if !people[r.ParentID] {
			errs = append(errs, fmt.Sprintf("relationship %s: unknown parent_id %q", r.ID, r.ParentID))
		}
		if !people[r.ChildID] {
			errs = append(errs, fmt.Sprintf("relationship %s: unknown child_id %q", r.ID, r.ChildID))
		}
	}
	events := map[string]bool{}
	for _, e := range s.Events {
		if e.ID == "" {
			errs = append(errs, "event with empty id")
			continue
		}
		if events[e.ID] {
			errs = append(errs, "duplicate event id: "+e.ID)
		}
		events[e.ID] = true
		if e.PersonID != "" && !people[e.PersonID] {
			errs = append(errs, fmt.Sprintf("event %s: unknown person_id %q", e.ID, e.PersonID))
		}
		for _, pid := range e.PersonIDs {
			if !people[pid] {
				errs = append(errs, fmt.Sprintf("event %s: unknown person_ids entry %q", e.ID, pid))
			}
		}
		if len(e.Sources) == 0 {
			errs = append(errs, "event has no source citation: "+e.ID)
		}
		if e.Status != "" && !oneOf(e.Status, "primary", "alternate", "disputed", "retracted") {
			errs = append(errs, fmt.Sprintf("event %s: bad status %q", e.ID, e.Status))
		}
		if e.Confidence != "" && !oneOf(e.Confidence, "confirmed", "high", "medium", "low", "unconfirmed", "unknown") {
			errs = append(errs, fmt.Sprintf("event %s: bad confidence %q", e.ID, e.Confidence))
		}
	}
	for _, e := range s.Events {
		for _, rel := range e.Relative {
			if rel.EventRef != "" && !events[rel.EventRef] {
				errs = append(errs, fmt.Sprintf("event %s: relative event_ref %q not found", e.ID, rel.EventRef))
			}
		}
	}
	return errs
}

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}
