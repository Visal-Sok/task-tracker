package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"sort"
	"text/tabwriter"

	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/task"
)

// statusItem is one task in a status snapshot.
type statusItem struct {
	ID        string   `json:"id"`
	Project   string   `json:"project"`
	Type      string   `json:"type"`
	Status    string   `json:"status"`
	Title     string   `json:"title"`
	Epic      string   `json:"epic"`
	EpicTitle string   `json:"epic_title"`
	ClaimedBy string   `json:"claimed_by"`
	ClaimedAt string   `json:"claimed_at"`
	Started   string   `json:"started"`
	Finished  string   `json:"finished"`
	Tags      []string `json:"tags"`
	Path      string   `json:"path"`
}

// statusEpic is an open epic with its progress.
type statusEpic struct {
	ID      string   `json:"id"`
	Project string   `json:"project"`
	Status  string   `json:"status"`
	Title   string   `json:"title"`
	Done    int      `json:"done"`
	Total   int      `json:"total"`
	Active  int      `json:"active"`
	Tags    []string `json:"tags"`
	Path    string   `json:"path"`
}

// snapshot is what `tt status --json` prints: everything a progress view
// needs in one read.
type snapshot struct {
	Projects []string     `json:"projects"`
	Counts   statusCounts `json:"counts"`
	Doing    []statusItem `json:"doing"`
	Epics    []statusEpic `json:"epics"`
	Recent   []statusItem `json:"recent"`
}

type statusCounts struct {
	Todo  int `json:"todo"`
	Doing int `json:"doing"`
}

const recentLimit = 10

func buildSnapshot(all []task.Task, projects []string) snapshot {
	byID := map[string]task.Task{}
	for _, t := range all {
		byID[t.ID] = t
	}
	item := func(t task.Task) statusItem {
		e := epicOf(t, byID)
		return statusItem{ID: t.ID, Project: t.Project, Type: t.Type, Status: t.Status, Title: t.Title,
			Epic: e, EpicTitle: byID[e].Title, ClaimedBy: t.ClaimedBy, ClaimedAt: t.ClaimedAt,
			Started: t.Started, Finished: t.Finished, Tags: nonNil(t.Tags), Path: t.Path}
	}
	s := snapshot{Projects: nonNil(projects), Doing: []statusItem{}, Epics: []statusEpic{}, Recent: []statusItem{}}
	var done []task.Task
	active := map[string]int{}
	for _, t := range all {
		if t.Type == "epic" {
			if t.Status == "done" {
				done = append(done, t)
			}
			continue
		}
		switch {
		case t.Status == "todo" && !store.IsArchived(t):
			s.Counts.Todo++
		case t.Status == "doing" && !store.IsArchived(t):
			s.Counts.Doing++
			s.Doing = append(s.Doing, item(t))
			active[epicOf(t, byID)]++
		case t.Status == "done":
			done = append(done, t)
		}
	}
	for _, t := range all {
		if t.Type != "epic" || store.IsArchived(t) {
			continue
		}
		d, tot := progress(all, t.ID)
		s.Epics = append(s.Epics, statusEpic{ID: t.ID, Project: t.Project, Status: t.Status, Title: t.Title,
			Done: d, Total: tot, Active: active[t.ID], Tags: nonNil(t.Tags), Path: t.Path})
	}
	sort.SliceStable(done, func(i, j int) bool {
		if done[i].Finished != done[j].Finished {
			return done[i].Finished > done[j].Finished
		}
		return store.Less(done[j].ID, done[i].ID)
	})
	for i, t := range done {
		if i == recentLimit {
			break
		}
		s.Recent = append(s.Recent, item(t))
	}
	return s
}

func nonNil(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

// cmdSnapshot prints work in flight and open epics; --json prints the full
// snapshot the GNOME extension and tmux popup read.
func (a *app) cmdSnapshot(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	p := fs.String("p", "", "")
	asJSON := fs.Bool("json", false, "")
	everything := fs.Bool("all", false, "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	project := ""
	if !*everything {
		var err error
		if project, err = a.projectOrAll(*p); err != nil {
			return err
		}
	}
	all, warns, err := a.tr.Store.All(project)
	if err != nil {
		return err
	}
	a.warn(warns)
	projects := []string{project}
	if project == "" {
		projects = a.cfg.Keys()
	}
	s := buildSnapshot(all, projects)
	if *asJSON {
		enc := json.NewEncoder(a.out)
		enc.SetIndent("", "  ")
		return enc.Encode(s)
	}
	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "DOING (%d)\t\t\t\n", s.Counts.Doing)
	for _, d := range s.Doing {
		fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", d.ID, d.ClaimedBy, d.Epic, d.Title)
	}
	fmt.Fprintln(w, "\t\t\t")
	fmt.Fprintf(w, "EPICS (%d)\t\t\t\n", len(s.Epics))
	for _, ep := range s.Epics {
		fmt.Fprintf(w, "  %s\t%s\t%d/%d\t%s\n", ep.ID, ep.Status, ep.Done, ep.Total, ep.Title)
	}
	return w.Flush()
}
