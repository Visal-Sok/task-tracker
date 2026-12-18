package store

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/Visal-Sok/task-tracker/internal/task"
)

// Filter selects items; zero fields match everything.
type Filter struct {
	Project, Status, Type, Parent, Tag string
	Claimed, Jira                      *bool
	Since                              string // YYYY-MM-DD: created, started or finished on or after
	Archived                           *bool
}

// IsArchived reports whether t was read from an archive folder.
func IsArchived(t task.Task) bool {
	return strings.Contains(filepath.ToSlash(t.Path), "/archive/")
}

// Match reports whether t passes every set field of f.
func Match(t task.Task, f Filter) bool {
	switch {
	case f.Project != "" && t.Project != f.Project,
		f.Status != "" && t.Status != f.Status,
		f.Type != "" && t.Type != f.Type,
		f.Parent != "" && t.Parent != f.Parent,
		f.Tag != "" && !hasTag(t, f.Tag),
		f.Claimed != nil && (t.ClaimedBy != "") != *f.Claimed,
		f.Jira != nil && t.Jira != *f.Jira,
		f.Archived != nil && IsArchived(t) != *f.Archived:
		return false
	}
	if f.Since != "" {
		latest := max(t.Created, t.Started, t.Finished)
		if latest < f.Since {
			return false
		}
	}
	return true
}

func hasTag(t task.Task, tag string) bool {
	for _, x := range t.Tags {
		if x == tag {
			return true
		}
	}
	return false
}

// Hit is a search result.
type Hit struct {
	Task  task.Task
	Score int
}

// Search scores a case-insensitive substring: 10 per title hit, 5 per tag
// containing it, 1 per body hit. Zero scores are dropped. Any title hit
// ranks above any tag-only hit, which ranks above body-only hits; then
// score, then id.
func Search(tasks []task.Task, query string) []Hit {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	type ranked struct {
		hit              Hit
		title, tag, body int
	}
	var rs []ranked
	for _, t := range tasks {
		r := ranked{title: strings.Count(strings.ToLower(t.Title), q), body: strings.Count(strings.ToLower(t.Body), q)}
		for _, tag := range t.Tags {
			if strings.Contains(strings.ToLower(tag), q) {
				r.tag++
			}
		}
		if score := 10*r.title + 5*r.tag + r.body; score > 0 {
			r.hit = Hit{Task: t, Score: score}
			rs = append(rs, r)
		}
	}
	// Title hits rank above tag hits, which rank above body hits, however
	// many body hits there are; score breaks ties within a rank.
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]
		if (a.title > 0) != (b.title > 0) {
			return a.title > 0
		}
		if (a.tag > 0) != (b.tag > 0) {
			return a.tag > 0
		}
		if a.hit.Score != b.hit.Score {
			return a.hit.Score > b.hit.Score
		}
		return Less(a.hit.Task.ID, b.hit.Task.ID)
	})
	hits := make([]Hit, len(rs))
	for i, r := range rs {
		hits[i] = r.hit
	}
	return hits
}
