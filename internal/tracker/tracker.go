// Package tracker is the one service layer behind the CLI and the MCP
// server. Every write runs inside the store lock, re-reads what it changes,
// and ends in one git commit "<id>: <action>".
package tracker

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // Asia/Phnom_Penh without relying on the host

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/task"
)

// Pusher sends an item to Jira. It may set t.JiraKey.
type Pusher interface {
	Push(t *task.Task, parent *task.Task, p config.Project) error
}

// Tracker ties config, store and Jira together. Now and Rand default to the
// wall clock and crypto/rand.
type Tracker struct {
	Cfg   config.Config
	Store store.Store
	Jira  Pusher
	Now   func() time.Time
	Rand  io.Reader
}

// Caller is who is acting: a client name, the claim id it holds, and
// whether it may override someone else's claim.
type Caller struct {
	Name, ClaimID string
	Force         bool
}

// AddInput describes a new item.
type AddInput struct {
	Title, Project, Type, Parent, Priority, Body, Plan, Spec string
	Jira                                                     bool
	Tags, Repos                                              []string
}

// UpdateInput changes an item; nil / empty fields are left alone.
type UpdateInput struct {
	ID                                           string
	Status, Title, Priority, Spec, Plan, Summary *string
	Jira                                         *bool
	AddTags, AddRepos, AddFiles, AddCommits      []string
	Note                                         string
}

var (
	phnomPenh = mustLoc()
	randMu    sync.Mutex
)

func mustLoc() *time.Location {
	loc, err := time.LoadLocation("Asia/Phnom_Penh")
	if err != nil {
		return time.FixedZone("ICT", 7*3600)
	}
	return loc
}

func (tr *Tracker) now() time.Time {
	if tr.Now != nil {
		return tr.Now().In(phnomPenh)
	}
	return time.Now().In(phnomPenh)
}

func (tr *Tracker) today() string { return tr.now().Format("2006-01-02") }

func (tr *Tracker) randHex(n int) (string, error) {
	b := make([]byte, n)
	r := tr.Rand
	if r == nil {
		r = rand.Reader
	}
	randMu.Lock()
	_, err := io.ReadFull(r, b)
	randMu.Unlock()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", b), nil
}

// actor names the caller in log lines: claim id, else client name, else you.
func actor(c Caller) string {
	switch {
	case c.ClaimID != "":
		return c.ClaimID
	case c.Name != "":
		return c.Name
	}
	return "you"
}

func validPriority(p string) bool { return p == "low" || p == "normal" || p == "high" }

func appendUnique(list []string, add ...string) []string {
	for _, a := range add {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		found := false
		for _, x := range list {
			if x == a {
				found = true
				break
			}
		}
		if !found {
			list = append(list, a)
		}
	}
	return list
}

// Add creates an item. Type defaults to task, or subtask under a task.
func (tr *Tracker) Add(in AddInput, c Caller) (task.Task, []string, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return task.Task{}, nil, errors.New("title is required")
	}
	proj, err := tr.Cfg.Project(in.Project)
	if err != nil {
		return task.Task{}, nil, err
	}
	if in.Priority == "" {
		in.Priority = "normal"
	}
	if !validPriority(in.Priority) {
		return task.Task{}, nil, fmt.Errorf("invalid priority %q: low, normal or high", in.Priority)
	}
	warnings, err := config.CheckTags(in.Tags, proj.KnownTags())
	if err != nil {
		return task.Task{}, nil, err
	}
	var out task.Task
	err = tr.Store.Locked(func() error {
		parentType := ""
		if in.Parent != "" {
			parent, err := tr.Store.Get(in.Parent)
			if err != nil {
				return err
			}
			if parent.Project != in.Project {
				return fmt.Errorf("parent %s is in project %s, not %s", parent.ID, parent.Project, in.Project)
			}
			if store.IsArchived(parent) {
				return fmt.Errorf("parent %s is archived", parent.ID)
			}
			parentType = parent.Type
		}
		if in.Type == "" {
			in.Type = "task"
			if parentType == "task" {
				in.Type = "subtask"
			}
		}
		if !task.ValidType(in.Type) {
			return fmt.Errorf("invalid type %q: epic, task or subtask", in.Type)
		}
		if !task.ValidParent(in.Type, parentType) {
			under := parentType
			if under == "" {
				under = "nothing"
			}
			return fmt.Errorf("invalid parent: %s cannot be under %s", in.Type, under)
		}
		id, err := tr.Store.NextID(in.Project)
		if err != nil {
			return err
		}
		t := task.Task{
			ID: id, Title: in.Title, Project: in.Project, Type: in.Type, Parent: in.Parent,
			Status: "todo", Priority: in.Priority, Jira: in.Jira, Repos: appendUnique(nil, in.Repos...),
			Spec: in.Spec, Tags: appendUnique(nil, in.Tags...), Created: tr.today(),
			Body: strings.TrimSpace(in.Body),
		}
		if t.Body != "" {
			t.Body += "\n"
		}
		if strings.TrimSpace(in.Plan) != "" {
			t.SetSection("Plan", in.Plan)
		}
		t.AppendLog(tr.today(), "created", actor(c))
		if t.Type == "task" && t.Parent == "" && !config.IsGeneric(t.Tags) {
			warnings = append(warnings, id+" has no epic: put feature work under one (set parent), or tag it bug/chore/… if it's a standalone fix")
		}
		warnings = append(warnings, tr.pushIfFlagged(&t)...)
		if err := tr.Store.Write(&t); err != nil {
			return err
		}
		out = t
		warnings = append(warnings, tr.commit(id+": add")...)
		return nil
	})
	return out, warnings, err
}

// pushIfFlagged pushes t when it is flagged and its project has a jira
// block. Failure only marks it pending. The caller writes t afterwards.
func (tr *Tracker) pushIfFlagged(t *task.Task) []string {
	proj, err := tr.Cfg.Project(t.Project)
	if !t.Jira || err != nil || proj.Jira == nil {
		return nil
	}
	w, _ := tr.push(t, proj)
	return w
}

// commit records the write in git. The file is already saved, so a failed
// commit is a warning: the next successful commit picks the change up.
func (tr *Tracker) commit(msg string) []string {
	if err := tr.Store.Commit(msg); err != nil {
		return []string{"saved; git commit failed: " + err.Error()}
	}
	return nil
}

// push sends t to Jira; failure marks it pending and is returned as both a
// warning and the error.
func (tr *Tracker) push(t *task.Task, proj config.Project) ([]string, error) {
	var warnings []string
	var parent *task.Task
	if t.Parent != "" {
		if p, err := tr.Store.Get(t.Parent); err == nil {
			parent = &p
		}
	}
	var err error
	if tr.Jira == nil {
		err = errors.New("jira not configured")
	} else {
		err = tr.Jira.Push(t, parent, proj)
	}
	if err != nil {
		t.JiraPending = true
		return append(warnings, "jira push failed: "+err.Error()), err
	}
	t.JiraPending = false
	if t.Type == "task" && t.Parent != "" && (parent == nil || parent.JiraKey == "") {
		warnings = append(warnings, fmt.Sprintf("parent %s not in Jira yet; pushed without link", t.Parent))
	}
	return warnings, nil
}

// Get returns an item and its direct children.
func (tr *Tracker) Get(id string) (task.Task, []task.Task, error) {
	t, err := tr.Store.Get(id)
	if err != nil {
		return task.Task{}, nil, err
	}
	all, _, err := tr.Store.All(t.Project)
	if err != nil {
		return task.Task{}, nil, err
	}
	var kids []task.Task
	for _, x := range all {
		if x.Parent == id {
			kids = append(kids, x)
		}
	}
	return t, kids, nil
}

// List returns the items matching f.
func (tr *Tracker) List(f store.Filter) ([]task.Task, []string, error) {
	all, warnings, err := tr.Store.All(f.Project)
	if err != nil {
		return nil, nil, err
	}
	var out []task.Task
	for _, t := range all {
		if store.Match(t, f) {
			out = append(out, t)
		}
	}
	return out, warnings, nil
}

// Progress counts an epic's tasks (not subtasks), dropped ones excluded.
func (tr *Tracker) Progress(epicID string) (int, int, error) {
	_, kids, err := tr.Get(epicID)
	if err != nil {
		return 0, 0, err
	}
	done, total := 0, 0
	for _, k := range kids {
		if k.Type != "task" || k.Status == "dropped" {
			continue
		}
		total++
		if k.Status == "done" {
			done++
		}
	}
	return done, total, nil
}

// Find searches a project ("" = all) for text.
func (tr *Tracker) Find(project, q string) ([]store.Hit, []string, error) {
	all, warnings, err := tr.Store.All(project)
	if err != nil {
		return nil, nil, err
	}
	return store.Search(all, q), warnings, nil
}

// WhoTouches returns claimed items whose files start with the given path or
// whose repos contain it. An absolute path is also tried relative to each
// project path.
func (tr *Tracker) WhoTouches(pathOrRepo string) ([]task.Task, error) {
	arg := strings.TrimSuffix(strings.TrimSpace(pathOrRepo), "/")
	if arg == "" {
		return nil, errors.New("path or repo is required")
	}
	all, _, err := tr.Store.All("")
	if err != nil {
		return nil, err
	}
	var out []task.Task
	for _, t := range all {
		if t.ClaimedBy == "" {
			continue
		}
		cands := []string{arg}
		if filepath.IsAbs(arg) {
			if p, err := tr.Cfg.Project(t.Project); err == nil {
				for _, root := range p.Paths {
					if rel, err := filepath.Rel(root, arg); err == nil && !strings.HasPrefix(rel, "..") {
						cands = append(cands, rel)
					}
				}
			}
		}
		if touches(t, cands) {
			out = append(out, t)
		}
	}
	return out, nil
}

func touches(t task.Task, cands []string) bool {
	for _, c := range cands {
		for _, r := range t.Repos {
			if r == c {
				return true
			}
		}
		for _, f := range t.Files {
			if f == c || strings.HasPrefix(f, c+"/") {
				return true
			}
		}
	}
	return false
}

// Tags counts tags in use in a project ("" = all).
func (tr *Tracker) Tags(project string) (map[string]int, error) {
	all, _, err := tr.Store.All(project)
	if err != nil {
		return nil, err
	}
	m := map[string]int{}
	for _, t := range all {
		for _, tag := range t.Tags {
			m[tag]++
		}
	}
	return m, nil
}

// Push sends one flagged item to Jira now.
func (tr *Tracker) Push(id string) ([]string, error) {
	var warnings []string
	err := tr.Store.Locked(func() error {
		t, err := tr.Store.Get(id)
		if err != nil {
			return err
		}
		proj, err := tr.Cfg.Project(t.Project)
		if err != nil {
			return err
		}
		if proj.Jira == nil {
			return fmt.Errorf("project %s has no jira block", t.Project)
		}
		if !t.Jira {
			return fmt.Errorf("%s is not flagged for jira; set jira: true first", id)
		}
		warnings, _ = tr.push(&t, proj)
		if err := tr.Store.Write(&t); err != nil {
			return err
		}
		warnings = append(warnings, tr.commit(id+": push")...)
		return nil
	})
	return warnings, err
}

// Sync retries every item with jira_pending, parents before children.
func (tr *Tracker) Sync() ([]string, error) {
	var warnings []string
	err := tr.Store.Locked(func() error {
		all, _, err := tr.Store.All("")
		if err != nil {
			return err
		}
		rank := map[string]int{"epic": 0, "task": 1, "subtask": 2}
		var pending []task.Task
		for _, t := range all {
			if t.JiraPending {
				pending = append(pending, t)
			}
		}
		sort.SliceStable(pending, func(i, j int) bool { return rank[pending[i].Type] < rank[pending[j].Type] })
		for i := range pending {
			t := &pending[i]
			proj, err := tr.Cfg.Project(t.Project)
			var pushErr error
			if err != nil || proj.Jira == nil || !t.Jira {
				t.JiraPending = false
			} else {
				var ws []string
				ws, pushErr = tr.push(t, proj)
				for _, w := range ws {
					warnings = append(warnings, t.ID+": "+w)
				}
			}
			if err := tr.Store.Write(t); err != nil {
				return err
			}
			// Jira unreachable: the rest would only time out one by one
			// while holding the lock. They stay pending for the next sync.
			var ne net.Error
			if errors.As(pushErr, &ne) || errors.Is(pushErr, context.DeadlineExceeded) {
				if left := len(pending) - i - 1; left > 0 {
					warnings = append(warnings, fmt.Sprintf("jira unreachable; %d more left pending", left))
				}
				break
			}
		}
		warnings = append(warnings, tr.commit("sync")...)
		return nil
	})
	return warnings, err
}
