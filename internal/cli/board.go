package cli

import (
	"flag"
	"fmt"
	"sort"

	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/task"
)

// epicOf returns the epic an item belongs to ("" when none).
func epicOf(t task.Task, byID map[string]task.Task) string {
	for i := 0; i < 3 && t.Parent != ""; i++ {
		p, ok := byID[t.Parent]
		if !ok {
			return ""
		}
		if p.Type == "epic" {
			return p.ID
		}
		t = p
	}
	return ""
}

// cmdBoard prints TODO, DOING and DONE (10 most recent) sections, items
// grouped under their epic, claimed items showing the claim id.
func (a *app) cmdBoard(args []string) error {
	fs := flag.NewFlagSet("board", flag.ContinueOnError)
	p := fs.String("p", "", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	project, err := a.projectOrAll(*p)
	if err != nil {
		return err
	}
	all, warns, err := a.tr.Store.All(project)
	if err != nil {
		return err
	}
	a.warn(warns)
	byID := map[string]task.Task{}
	for _, t := range all {
		byID[t.ID] = t
	}
	var todo, doing, done []task.Task
	for _, t := range all {
		if t.Type == "epic" {
			continue
		}
		switch {
		case t.Status == "todo" && !store.IsArchived(t):
			todo = append(todo, t)
		case t.Status == "doing" && !store.IsArchived(t):
			doing = append(doing, t)
		case t.Status == "done":
			done = append(done, t)
		}
	}
	sort.SliceStable(done, func(i, j int) bool {
		if done[i].Finished != done[j].Finished {
			return done[i].Finished > done[j].Finished
		}
		return store.Less(done[j].ID, done[i].ID)
	})
	if len(done) > 10 {
		done = done[:10]
	}
	a.section("TODO", todo, all, byID)
	a.section("DOING", doing, all, byID)
	a.section("DONE (10 most recent)", done, all, byID)
	return nil
}

func (a *app) section(name string, items, all []task.Task, byID map[string]task.Task) {
	fmt.Fprintf(a.out, "%s\n", name)
	if len(items) == 0 {
		fmt.Fprintln(a.out, "  (none)")
	}
	groups := map[string][]task.Task{}
	var order []string
	for _, t := range items {
		e := epicOf(t, byID)
		if _, ok := groups[e]; !ok {
			order = append(order, e)
		}
		groups[e] = append(groups[e], t)
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i] == "" || order[j] == "" {
			return order[j] == ""
		}
		return store.Less(order[i], order[j])
	})
	for _, e := range order {
		if e == "" {
			fmt.Fprintln(a.out, "  (no epic)")
		} else {
			d, tot := progress(all, e)
			fmt.Fprintf(a.out, "  %s %s (%d/%d)\n", e, byID[e].Title, d, tot)
		}
		for _, t := range groups[e] {
			indent := "    "
			if t.Type == "subtask" {
				indent = "      "
			}
			claim := ""
			if t.ClaimedBy != "" {
				claim = " [" + t.ClaimedBy + "]"
			}
			fmt.Fprintf(a.out, "%s%s %s%s\n", indent, t.ID, t.Title, claim)
		}
	}
	fmt.Fprintln(a.out)
}
