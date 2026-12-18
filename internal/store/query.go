package store

import (
	"path/filepath"
	"sort"
	"strings"

	"tt/internal/task"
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
// containing it, 1 per body hit. Zero scores are dropped; results sort by
// score, then id.
func Search(tasks []task.Task, query string) []Hit {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var hits []Hit
	for _, t := range tasks {
		score := 10*strings.Count(strings.ToLower(t.Title), q) + strings.Count(strings.ToLower(t.Body), q)
		for _, tag := range t.Tags {
			if strings.Contains(strings.ToLower(tag), q) {
				score += 5
			}
		}
		if score > 0 {
			hits = append(hits, Hit{Task: t, Score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return Less(hits[i].Task.ID, hits[j].Task.ID)
	})
	return hits
}
