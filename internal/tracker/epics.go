package tracker

import (
	"fmt"
	"strings"
	"time"

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/task"
)

func closed(status string) bool {
	return status == "done" || status == "parked" || status == "dropped"
}

// descendants returns every item below id, depth first, in id order.
func descendants(all []task.Task, id string) []task.Task {
	var out []task.Task
	for _, t := range all {
		if t.Parent == id {
			out = append(out, t)
			out = append(out, descendants(all, t.ID)...)
		}
	}
	return out
}

// Update changes fields, status, notes and lists of an item. A claimed item
// needs its claim id or Force. Closing an epic checks its summary and open
// tasks, then archives it with every descendant.
func (tr *Tracker) Update(in UpdateInput, c Caller) (task.Task, []string, error) {
	var out task.Task
	var warnings []string
	err := tr.Store.Locked(func() error {
		t, err := tr.Store.Get(in.ID)
		if err != nil {
			return err
		}
		if err := checkClaim(t, c); err != nil {
			return err
		}
		proj, err := tr.Cfg.Project(t.Project)
		if err != nil {
			return err
		}
		today := tr.today()
		var changed []string

		if in.Title != nil && strings.TrimSpace(*in.Title) != "" && *in.Title != t.Title {
			t.Title = strings.TrimSpace(*in.Title)
			changed = append(changed, "title")
		}
		if in.Priority != nil && *in.Priority != t.Priority {
			if !validPriority(*in.Priority) {
				return fmt.Errorf("invalid priority %q: low, normal or high", *in.Priority)
			}
			t.Priority = *in.Priority
			changed = append(changed, "priority")
		}
		if in.Spec != nil && *in.Spec != t.Spec {
			t.Spec = *in.Spec
			changed = append(changed, "spec")
		}
		if in.Jira != nil && *in.Jira != t.Jira {
			t.Jira = *in.Jira
			changed = append(changed, "jira")
		}
		if in.Plan != nil {
			t.SetSection("Plan", *in.Plan)
			changed = append(changed, "plan")
		}
		if in.Summary != nil {
			t.SetSection("Summary", *in.Summary)
			changed = append(changed, "summary")
		}
		if len(in.AddTags) > 0 {
			w, err := config.CheckTags(in.AddTags, proj.KnownTags())
			if err != nil {
				return err
			}
			warnings = append(warnings, w...)
			t.Tags = appendUnique(t.Tags, in.AddTags...)
			changed = append(changed, "tags")
		}
		if len(in.AddRepos) > 0 {
			t.Repos = appendUnique(t.Repos, in.AddRepos...)
			changed = append(changed, "repos")
		}
		if len(in.AddFiles) > 0 {
			t.Files = appendUnique(t.Files, in.AddFiles...)
			changed = append(changed, "files")
		}
		if len(in.AddCommits) > 0 {
			t.Commits = appendUnique(t.Commits, in.AddCommits...)
			changed = append(changed, "commits")
		}

		action := "update"
		var archive []task.Task
		if in.Status != nil && *in.Status != t.Status {
			s := *in.Status
			if !task.ValidStatus(s) {
				return fmt.Errorf("invalid status %q: todo, doing, done, parked or dropped", s)
			}
			if store.IsArchived(t) {
				return fmt.Errorf("%s is archived; its status can't change", t.ID)
			}
			if t.Type == "epic" && closed(s) {
				if s == "done" && t.Section("Summary") == "" {
					return fmt.Errorf("epic needs a summary")
				}
				all, _, err := tr.Store.All(t.Project)
				if err != nil {
					return err
				}
				archive = descendants(all, t.ID)
				var open []string
				for _, d := range archive {
					if d.Status == "todo" || d.Status == "doing" {
						open = append(open, d.ID)
					}
				}
				if len(open) > 0 {
					return fmt.Errorf("open tasks: %s", strings.Join(open, ", "))
				}
			}
			t.Status = s
			if closed(s) {
				t.ClaimedBy, t.ClaimedAt = "", ""
			}
			if s == "done" || s == "dropped" {
				t.Finished = today
			}
			if s == "doing" && t.Started == "" {
				t.Started = today
			}
			action = s
			t.AppendLog(today, s, actor(c))
		}
		if note := strings.TrimSpace(in.Note); note != "" {
			t.AppendLog(today, note, actor(c))
		} else if action == "update" {
			if len(changed) == 0 {
				return fmt.Errorf("nothing to update")
			}
			t.AppendLog(today, "updated "+strings.Join(changed, ", "), actor(c))
		}

		warnings = append(warnings, tr.pushIfFlagged(&t)...)
		if archive != nil || (t.Type == "epic" && closed(t.Status) && !store.IsArchived(t)) {
			month := today[:7]
			if t.Finished != "" {
				month = t.Finished[:7]
			}
			for i := range archive {
				if err := tr.Store.MoveToArchive(&archive[i], month); err != nil {
					return err
				}
			}
			if err := tr.Store.MoveToArchive(&t, month); err != nil {
				return err
			}
		} else if err := tr.Store.Write(&t); err != nil {
			return err
		}
		out = t
		warnings = append(warnings, tr.commit(t.ID+": "+action)...)
		return nil
	})
	return out, warnings, err
}

// DraftSummary lists an epic's tasks with status, subtasks, commits and the
// last three log lines of each, as a starting point for its summary.
func (tr *Tracker) DraftSummary(epicID string) (string, error) {
	epic, err := tr.Store.Get(epicID)
	if err != nil {
		return "", err
	}
	if epic.Type != "epic" {
		return "", fmt.Errorf("%s is a %s, not an epic", epicID, epic.Type)
	}
	all, _, err := tr.Store.All(epic.Project)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Draft summary for %s %s\n\n", epic.ID, epic.Title)
	var write func(t task.Task, depth int)
	write = func(t task.Task, depth int) {
		ind := strings.Repeat("  ", depth)
		fmt.Fprintf(&b, "%s- %s %s %s\n", ind, t.ID, t.Status, t.Title)
		if len(t.Commits) > 0 {
			fmt.Fprintf(&b, "%s  commits: %s\n", ind, strings.Join(t.Commits, ", "))
		}
		logs := logLines(t)
		if len(logs) > 3 {
			logs = logs[len(logs)-3:]
		}
		for _, l := range logs {
			fmt.Fprintf(&b, "%s  log: %s\n", ind, l)
		}
		for _, k := range all {
			if k.Parent == t.ID {
				write(k, depth+1)
			}
		}
	}
	any := false
	for _, k := range all {
		if k.Parent == epic.ID {
			write(k, 0)
			any = true
		}
	}
	if !any {
		b.WriteString("(no tasks)\n")
	}
	return b.String(), nil
}

func logLines(t task.Task) []string {
	var out []string
	for _, l := range strings.Split(t.Section("Log"), "\n") {
		if l = strings.TrimPrefix(strings.TrimSpace(l), "- "); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// ArchiveStale moves standalone done tasks (and their subtasks) finished
// more than olderThan ago to archive/<month finished>/.
func (tr *Tracker) ArchiveStale(project string, olderThan time.Duration) (int, error) {
	n := 0
	err := tr.Store.Locked(func() error {
		all, _, err := tr.Store.All(project)
		if err != nil {
			return err
		}
		cutoff := tr.now().Add(-olderThan).Format("2006-01-02")
		for _, t := range all {
			if t.Type != "task" || t.Parent != "" || t.Status != "done" || store.IsArchived(t) ||
				len(t.Finished) < 7 || t.Finished >= cutoff {
				continue
			}
			kids := descendants(all, t.ID)
			open := false
			for _, d := range kids {
				if d.Status == "todo" || d.Status == "doing" {
					open = true
				}
			}
			if open {
				continue // archiving would bury live subtasks
			}
			month := t.Finished[:7]
			for _, d := range kids {
				if !store.IsArchived(d) {
					if err := tr.Store.MoveToArchive(&d, month); err != nil {
						return err
					}
				}
			}
			if err := tr.Store.MoveToArchive(&t, month); err != nil {
				return err
			}
			n++
		}
		name := project
		if name == "" {
			name = "all"
		}
		return tr.Store.Commit(fmt.Sprintf("%s: archive %d stale tasks", name, n))
	})
	return n, err
}
