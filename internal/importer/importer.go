// Package importer turns the WMS memory index (HISTORY.md, MEMORY.md) into
// unclaimed epics, once.
package importer

import (
	"bufio"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/Visal-Sok/task-tracker/internal/tracker"
)

// Entry is one note to import.
type Entry struct {
	Title, Note, Desc, Section, Status string
	Tags                               []string
}

var (
	linkRe     = regexp.MustCompile(`^\[([^\]]+)\]\(([^)]+)\)`)
	sectionTag = map[string]string{
		"Billing and Odoo":                     "billing",
		"CFS":                                  "cfs",
		"Cycle count":                          "cycle-count",
		"Customer portal and mobile":           "portal",
		"Dashboards and KPIs":                  "reports",
		"Transfers, picking and stock":         "picking",
		"Platform and frontend infrastructure": "infra",
	}
)

const dash = " — "

// ParseHistory reads "- [Title](file.md) — desc" lines under "## Section"
// headings; every entry is done.
func ParseHistory(r io.Reader) []Entry {
	var out []Entry
	section := ""
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "## ") {
			section = strings.TrimSpace(line[3:])
			continue
		}
		if !strings.HasPrefix(line, "- [") {
			continue
		}
		m := linkRe.FindStringSubmatch(line[2:])
		if m == nil {
			continue
		}
		rest := strings.TrimSpace(line[2+len(m[0]):])
		desc := strings.TrimSpace(strings.TrimPrefix(rest, strings.TrimSpace(dash)))
		tags := []string{"imported"}
		if t, ok := sectionTag[section]; ok {
			tags = append(tags, t)
		}
		out = append(out, Entry{Title: m[1], Note: m[2], Desc: desc, Section: section, Status: "done", Tags: tags})
	}
	return out
}

// ParseMemory reads the "- In flight:" and "- Built, awaiting prod:" lines;
// each "[Title](file.md)" split on " · " is one doing entry. A trailing
// " — …" on the awaiting-prod line is every entry's description.
func ParseMemory(r io.Reader) []Entry {
	var out []Entry
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		var rest string
		var tags []string
		switch {
		case strings.HasPrefix(line, "- In flight:"):
			rest, tags = strings.TrimPrefix(line, "- In flight:"), []string{"imported"}
		case strings.HasPrefix(line, "- Built, awaiting prod:"):
			rest, tags = strings.TrimPrefix(line, "- Built, awaiting prod:"), []string{"imported", "awaiting-prod"}
		default:
			continue
		}
		desc := ""
		if i := strings.LastIndex(rest, dash); i >= 0 && !strings.Contains(rest[i:], "](") {
			desc = strings.TrimSpace(rest[i+len(dash):])
			rest = rest[:i]
		}
		for _, part := range strings.Split(rest, " · ") {
			m := linkRe.FindStringSubmatch(strings.TrimSpace(part))
			if m == nil {
				continue
			}
			out = append(out, Entry{Title: m[1], Note: m[2], Desc: desc, Status: "doing", Tags: append([]string{}, tags...)})
		}
	}
	return out
}

// Import adds each entry as an unclaimed epic in project, skipping entries
// whose note path already appears in an item body. Done entries get a
// summary pointing at the note and are archived. With dryRun nothing is
// written; the count is what would be added.
func Import(tr *tracker.Tracker, project, notesDir string, es []Entry, dryRun bool, out io.Writer) (int, error) {
	all, _, err := tr.Store.All(project)
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	for _, t := range all {
		for _, l := range strings.Split(t.Body, "\n") {
			if strings.HasPrefix(l, "Memory note: ") {
				seen[strings.TrimSpace(l)] = true
			}
		}
	}
	c := tracker.Caller{Name: "import"}
	added := 0
	warned := map[string]bool{}
	for _, e := range es {
		note := path.Join(notesDir, e.Note)
		marker := "Memory note: " + note
		if seen[marker] {
			continue
		}
		seen[marker] = true
		if dryRun {
			fmt.Fprintf(out, "would add %s epic: %s\n", e.Status, e.Title)
			added++
			continue
		}
		body := marker
		if e.Desc != "" {
			body = e.Desc + "\n\n" + marker
		}
		t, warns, err := tr.Add(tracker.AddInput{Title: e.Title, Project: project, Type: "epic", Body: body, Tags: e.Tags}, c)
		if err != nil {
			return added, fmt.Errorf("%s: %w", e.Title, err)
		}
		for _, w := range warns {
			if !warned[w] {
				warned[w] = true
				fmt.Fprintf(out, "warning: %s\n", w)
			}
		}
		status := e.Status
		in := tracker.UpdateInput{ID: t.ID, Status: &status}
		if status == "done" {
			summary := "Imported from memory; see " + note + "."
			in.Summary = &summary
		}
		if _, _, err := tr.Update(in, c); err != nil {
			return added, fmt.Errorf("%s: %w", t.ID, err)
		}
		fmt.Fprintf(out, "%s %s epic: %s\n", t.ID, e.Status, e.Title)
		added++
	}
	return added, nil
}
