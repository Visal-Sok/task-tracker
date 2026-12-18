// Package mcpserver exposes the tracker as MCP tools. Each call acts as the
// connected client (its initialize clientInfo.name), with the claim id and
// force flag it passes.
package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/task"
	"github.com/Visal-Sok/task-tracker/internal/tracker"
)

const workflow = `tt tracks epics (features), tasks and subtasks per project as markdown files under ~/.task-tracker/<project>/ (plain files, greppable).
Workflow: search_tasks before starting, so work isn't done twice. New feature work goes under an epic: find a matching epic first (list_tasks type "epic" or search_tasks); if none fits, create the epic, then the task under it. claim_task before changing code and keep the returned claim id; pass it as claim_id on every update_task / release_task for that item. While working, record each file you change with add_files (paths relative to the project folder). Finish with update_task status "done" plus add_commits ("repo@sha"). Epics close with draft_summary, then update_task status "done" with an edited summary. If a repo has uncommitted changes you didn't make, call who_touches: they belong to someone's claim, so leave them alone (no revert, no commit) and commit your own files by path. Use force only when the user explicitly told you to take over or override a claim.`

// epicRule tells agents when a task may stand alone.
var epicRule = "Put a task under an epic (parent) unless it is a standalone fix or small improvement tagged " + strings.Join(config.GenericTags, ", ") + "; other standalone tasks get a warning."

var tagHelp = "Tags: lowercase [a-z0-9-]. Kind: " + strings.Join(config.KindTags, ", ") +
	". Area: " + strings.Join(config.AreaTags, ", ") + ", plus each project's own tags (see list_tags)."

type server struct {
	base *tracker.Tracker
	cwd  string
}

// New builds the MCP server over a tracker; cwd picks the default project.
func New(tr *tracker.Tracker, cwd string) *mcp.Server {
	s := &server{base: tr, cwd: cwd}
	srv := mcp.NewServer(&mcp.Implementation{Name: "tt", Version: "1.0.0"}, &mcp.ServerOptions{Instructions: workflow + "\n" + tagHelp})

	mcp.AddTool(srv, &mcp.Tool{Name: "list_projects", Description: "List registered projects: key, name, folders and Jira project."}, s.listProjects)
	mcp.AddTool(srv, &mcp.Tool{Name: "list_tasks", Description: "List items with filters. Project defaults to the one of the working folder (else all). Archived items are hidden unless archived is true. Epics include progress done/total."}, s.listTasks)
	mcp.AddTool(srv, &mcp.Tool{Name: "get_task", Description: "Get one item (front matter, body with plan, summary and log) and its direct children."}, s.getTask)
	mcp.AddTool(srv, &mcp.Tool{Name: "search_tasks", Description: "Search titles, tags and bodies (case-insensitive substring), archive included; title hits rank above body hits. Search before starting work."}, s.searchTasks)
	mcp.AddTool(srv, &mcp.Tool{Name: "create_task", Description: "Create an epic, task or subtask. Type defaults to task, or subtask under a task. A task's parent is an epic or empty; a subtask's parent is a task. " + epicRule + " Project defaults to the working folder's. " + tagHelp}, s.createTask)
	mcp.AddTool(srv, &mcp.Tool{Name: "claim_task", Description: "Claim a task or subtask before changing code; sets status doing and returns a claim id. Keep the claim id and pass it as claim_id on every later write to this item. Epics are not claimed. force takes over someone else's claim: only when the user explicitly said so."}, s.claimTask)
	mcp.AddTool(srv, &mcp.Tool{Name: "release_task", Description: "Release your claim (pass claim_id); the item goes back to todo."}, s.releaseTask)
	mcp.AddTool(srv, &mcp.Tool{Name: "update_task", Description: "Change an item. A claimed item needs its claim_id. Set status (todo, doing, done, parked, dropped), title, priority, spec, plan, summary, jira; add tags, repos, files (each file you change), commits (repo@sha); note appends a log line. Done/parked/dropped release the claim. An epic needs a summary to be done and no open tasks; closing it archives it with all its tasks. " + tagHelp}, s.updateTask)
	mcp.AddTool(srv, &mcp.Tool{Name: "draft_summary", Description: "Draft an epic summary from its tasks, statuses, commits and recent log lines. Edit it into prose, then pass it as summary with status done."}, s.draftSummary)
	mcp.AddTool(srv, &mcp.Tool{Name: "who_touches", Description: "Which claims changed this file path or repo (from recorded files and repos). Use it when a repo has uncommitted changes you didn't make, and leave those changes alone."}, s.whoTouches)
	mcp.AddTool(srv, &mcp.Tool{Name: "list_tags", Description: "Known tags (shared kind and area tags plus the project's own) and tags in use with counts. " + tagHelp}, s.listTags)
	mcp.AddTool(srv, &mcp.Tool{Name: "push_to_jira", Description: "Push one flagged item to Jira now (id), or retry every pending push (no id)."}, s.pushToJira)
	return srv
}

// tr returns a tracker with freshly loaded config, so projects registered
// while the server runs are seen.
func (s *server) tr() (*tracker.Tracker, error) {
	t := *s.base
	if s.base.Cfg.Root != "" {
		cfg, err := config.Load(s.base.Cfg.Root)
		if err != nil {
			return nil, err
		}
		t.Cfg = cfg
	}
	return &t, nil
}

func clientName(req *mcp.CallToolRequest) string {
	if req != nil && req.Session != nil {
		if p := req.Session.InitializeParams(); p != nil && p.ClientInfo != nil && p.ClientInfo.Name != "" {
			return p.ClientInfo.Name
		}
	}
	return "mcp"
}

func caller(req *mcp.CallToolRequest, claimID string, force bool) tracker.Caller {
	return tracker.Caller{Name: clientName(req), ClaimID: claimID, Force: force}
}

func (s *server) projectOrAll(tr *tracker.Tracker, p string) (string, error) {
	if p != "" {
		_, err := tr.Cfg.Project(p)
		return p, err
	}
	if proj, err := tr.Cfg.ProjectFor(s.cwd); err == nil {
		return proj.Key, nil
	}
	return "", nil
}

// ---- views ----

// TaskView is a full item as JSON.
type TaskView struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Project     string   `json:"project"`
	Type        string   `json:"type"`
	Parent      string   `json:"parent,omitempty"`
	Status      string   `json:"status"`
	ClaimedBy   string   `json:"claimed_by,omitempty"`
	ClaimedAt   string   `json:"claimed_at,omitempty"`
	Priority    string   `json:"priority"`
	Jira        bool     `json:"jira"`
	JiraKey     string   `json:"jira_key,omitempty"`
	JiraPending bool     `json:"jira_pending,omitempty"`
	Repos       []string `json:"repos,omitempty"`
	Files       []string `json:"files,omitempty"`
	Spec        string   `json:"spec,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Commits     []string `json:"commits,omitempty"`
	Created     string   `json:"created,omitempty"`
	Started     string   `json:"started,omitempty"`
	Finished    string   `json:"finished,omitempty"`
	Body        string   `json:"body,omitempty"`
	Path        string   `json:"path"`
}

func view(t task.Task) TaskView {
	return TaskView{ID: t.ID, Title: t.Title, Project: t.Project, Type: t.Type, Parent: t.Parent, Status: t.Status,
		ClaimedBy: t.ClaimedBy, ClaimedAt: t.ClaimedAt, Priority: t.Priority, Jira: t.Jira, JiraKey: t.JiraKey,
		JiraPending: t.JiraPending, Repos: t.Repos, Files: t.Files, Spec: t.Spec, Tags: t.Tags, Commits: t.Commits,
		Created: t.Created, Started: t.Started, Finished: t.Finished, Body: t.Body, Path: t.Path}
}

// TaskLine is one row of list_tasks.
type TaskLine struct {
	ID        string   `json:"id"`
	Type      string   `json:"type"`
	Parent    string   `json:"parent,omitempty"`
	Title     string   `json:"title"`
	Status    string   `json:"status"`
	Tags      []string `json:"tags,omitempty"`
	ClaimedBy string   `json:"claimed_by,omitempty"`
	ClaimedAt string   `json:"claimed_at,omitempty"`
	JiraKey   string   `json:"jira_key,omitempty"`
	Progress  string   `json:"progress,omitempty"`
}

// TaskResult is one item plus warnings.
type TaskResult struct {
	Task     TaskView `json:"task"`
	Warnings []string `json:"warnings,omitempty"`
}

// ---- tools ----

// ProjectView is one registered project.
type ProjectView struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Paths       []string `json:"paths"`
	JiraProject string   `json:"jira_project,omitempty"`
}

// ProjectsResult is list_projects' output.
type ProjectsResult struct {
	Projects []ProjectView `json:"projects"`
}

func (s *server) listProjects(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ProjectsResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, ProjectsResult{}, err
	}
	out := ProjectsResult{Projects: []ProjectView{}}
	for _, k := range tr.Cfg.Keys() {
		p := tr.Cfg.Projects[k]
		v := ProjectView{Key: k, Name: p.Name, Paths: p.Paths}
		if p.Jira != nil {
			v.JiraProject = p.Jira.Project
		}
		out.Projects = append(out.Projects, v)
	}
	return nil, out, nil
}

// ListInput filters list_tasks.
type ListInput struct {
	Project  string `json:"project,omitempty" jsonschema:"project key; default: the working folder's project, else all"`
	Status   string `json:"status,omitempty" jsonschema:"todo, doing, done, parked or dropped"`
	Type     string `json:"type,omitempty" jsonschema:"epic, task or subtask"`
	Parent   string `json:"parent,omitempty" jsonschema:"parent id"`
	Tag      string `json:"tag,omitempty"`
	Claimed  *bool  `json:"claimed,omitempty" jsonschema:"only claimed (true) or unclaimed (false) items"`
	Jira     *bool  `json:"jira,omitempty" jsonschema:"only items flagged (true) or not flagged (false) for Jira"`
	Since    string `json:"since,omitempty" jsonschema:"YYYY-MM-DD: created, started or finished on or after"`
	Archived *bool  `json:"archived,omitempty" jsonschema:"true includes archived items; default hides them"`
}

// ListResult is list_tasks' output.
type ListResult struct {
	Tasks    []TaskLine `json:"tasks"`
	Warnings []string   `json:"warnings,omitempty"`
}

func (s *server) listTasks(_ context.Context, _ *mcp.CallToolRequest, in ListInput) (*mcp.CallToolResult, ListResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, ListResult{}, err
	}
	project, err := s.projectOrAll(tr, in.Project)
	if err != nil {
		return nil, ListResult{}, err
	}
	f := store.Filter{Project: project, Status: in.Status, Type: in.Type, Parent: in.Parent, Tag: in.Tag,
		Claimed: in.Claimed, Jira: in.Jira, Since: in.Since}
	no := false
	if in.Archived == nil || !*in.Archived {
		f.Archived = &no
	}
	all, warns, err := tr.Store.All(project)
	if err != nil {
		return nil, ListResult{}, err
	}
	out := ListResult{Tasks: []TaskLine{}, Warnings: warns}
	for _, t := range all {
		if !store.Match(t, f) {
			continue
		}
		line := TaskLine{ID: t.ID, Type: t.Type, Parent: t.Parent, Title: t.Title, Status: t.Status, Tags: t.Tags,
			ClaimedBy: t.ClaimedBy, ClaimedAt: t.ClaimedAt, JiraKey: t.JiraKey}
		if t.Type == "epic" {
			done, total := 0, 0
			for _, k := range all {
				if k.Parent == t.ID && k.Type == "task" && k.Status != "dropped" {
					total++
					if k.Status == "done" {
						done++
					}
				}
			}
			line.Progress = fmt.Sprintf("%d/%d", done, total)
		}
		out.Tasks = append(out.Tasks, line)
	}
	return nil, out, nil
}

// IDInput names one item.
type IDInput struct {
	ID string `json:"id" jsonschema:"item id, e.g. wms-42"`
}

// GetResult is get_task's output.
type GetResult struct {
	Task     TaskView   `json:"task"`
	Children []TaskView `json:"children"`
}

func (s *server) getTask(_ context.Context, _ *mcp.CallToolRequest, in IDInput) (*mcp.CallToolResult, GetResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, GetResult{}, err
	}
	t, kids, err := tr.Get(in.ID)
	if err != nil {
		return nil, GetResult{}, err
	}
	out := GetResult{Task: view(t), Children: []TaskView{}}
	for _, k := range kids {
		out.Children = append(out.Children, view(k))
	}
	return nil, out, nil
}

// SearchInput is search_tasks' input.
type SearchInput struct {
	Query   string `json:"query" jsonschema:"text to find"`
	Project string `json:"project,omitempty" jsonschema:"project key; default: the working folder's project, else all"`
}

// Hit is one search result.
type Hit struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Score  int    `json:"score"`
}

// SearchResult is search_tasks' output.
type SearchResult struct {
	Hits     []Hit    `json:"hits"`
	Warnings []string `json:"warnings,omitempty"`
}

func (s *server) searchTasks(_ context.Context, _ *mcp.CallToolRequest, in SearchInput) (*mcp.CallToolResult, SearchResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, SearchResult{}, err
	}
	project, err := s.projectOrAll(tr, in.Project)
	if err != nil {
		return nil, SearchResult{}, err
	}
	hits, warns, err := tr.Find(project, in.Query)
	if err != nil {
		return nil, SearchResult{}, err
	}
	out := SearchResult{Hits: []Hit{}, Warnings: warns}
	for _, h := range hits {
		out.Hits = append(out.Hits, Hit{ID: h.Task.ID, Type: h.Task.Type, Title: h.Task.Title, Status: h.Task.Status, Score: h.Score})
	}
	return nil, out, nil
}

// CreateInput is create_task's input.
type CreateInput struct {
	Title    string   `json:"title"`
	Project  string   `json:"project,omitempty" jsonschema:"project key; default: the working folder's project"`
	Type     string   `json:"type,omitempty" jsonschema:"epic, task or subtask"`
	Parent   string   `json:"parent,omitempty" jsonschema:"epic id for a task, task id for a subtask"`
	Body     string   `json:"body,omitempty" jsonschema:"free notes: scope, decisions, links"`
	Plan     string   `json:"plan,omitempty" jsonschema:"## Plan section (epics)"`
	Tags     []string `json:"tags,omitempty"`
	Repos    []string `json:"repos,omitempty"`
	Spec     string   `json:"spec,omitempty" jsonschema:"spec file name"`
	Priority string   `json:"priority,omitempty" jsonschema:"low, normal or high"`
	Jira     bool     `json:"jira,omitempty" jsonschema:"push to Jira"`
}

func (s *server) createTask(_ context.Context, req *mcp.CallToolRequest, in CreateInput) (*mcp.CallToolResult, TaskResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, TaskResult{}, err
	}
	project := in.Project
	if project == "" && in.Parent != "" {
		project, _ = store.SplitID(in.Parent)
	}
	if project == "" {
		p, err := tr.Cfg.ProjectFor(s.cwd)
		if err != nil {
			return nil, TaskResult{}, err
		}
		project = p.Key
	}
	t, warns, err := tr.Add(tracker.AddInput{Title: in.Title, Project: project, Type: in.Type, Parent: in.Parent,
		Priority: in.Priority, Body: in.Body, Plan: in.Plan, Spec: in.Spec, Jira: in.Jira, Tags: in.Tags, Repos: in.Repos},
		caller(req, "", false))
	if err != nil {
		return nil, TaskResult{}, err
	}
	return nil, TaskResult{Task: view(t), Warnings: warns}, nil
}

// ClaimInput is claim_task's input.
type ClaimInput struct {
	ID    string `json:"id"`
	Force bool   `json:"force,omitempty" jsonschema:"take over another claim; only when the user explicitly said so"`
}

// ClaimResult is claim_task's output.
type ClaimResult struct {
	ClaimID  string   `json:"claim_id"`
	Task     TaskView `json:"task"`
	Warnings []string `json:"warnings,omitempty"`
}

func (s *server) claimTask(_ context.Context, req *mcp.CallToolRequest, in ClaimInput) (*mcp.CallToolResult, ClaimResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, ClaimResult{}, err
	}
	id, warns, err := tr.Claim(in.ID, caller(req, "", in.Force))
	if err != nil {
		return nil, ClaimResult{}, err
	}
	t, err := tr.Store.Get(in.ID)
	if err != nil {
		return nil, ClaimResult{}, err
	}
	return nil, ClaimResult{ClaimID: id, Task: view(t), Warnings: warns}, nil
}

// ReleaseInput is release_task's input.
type ReleaseInput struct {
	ID      string `json:"id"`
	ClaimID string `json:"claim_id,omitempty" jsonschema:"the claim id claim_task returned"`
	Force   bool   `json:"force,omitempty" jsonschema:"release someone else's claim; only when the user explicitly said so"`
}

func (s *server) releaseTask(_ context.Context, req *mcp.CallToolRequest, in ReleaseInput) (*mcp.CallToolResult, TaskResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, TaskResult{}, err
	}
	ws, err := tr.Release(in.ID, caller(req, in.ClaimID, in.Force))
	if err != nil {
		return nil, TaskResult{}, err
	}
	t, err := tr.Store.Get(in.ID)
	if err != nil {
		return nil, TaskResult{}, err
	}
	return nil, TaskResult{Task: view(t), Warnings: ws}, nil
}

// UpdateInput is update_task's input.
type UpdateInput struct {
	ID         string   `json:"id"`
	ClaimID    string   `json:"claim_id,omitempty" jsonschema:"required when the item is claimed: the id claim_task returned"`
	Force      bool     `json:"force,omitempty" jsonschema:"override someone else's claim; only when the user explicitly said so"`
	Status     *string  `json:"status,omitempty" jsonschema:"todo, doing, done, parked or dropped"`
	Title      *string  `json:"title,omitempty"`
	Priority   *string  `json:"priority,omitempty" jsonschema:"low, normal or high"`
	Spec       *string  `json:"spec,omitempty"`
	Plan       *string  `json:"plan,omitempty" jsonschema:"replaces the ## Plan section"`
	Summary    *string  `json:"summary,omitempty" jsonschema:"replaces the ## Summary section; required to close an epic"`
	Jira       *bool    `json:"jira,omitempty"`
	AddTags    []string `json:"add_tags,omitempty"`
	AddRepos   []string `json:"add_repos,omitempty"`
	AddFiles   []string `json:"add_files,omitempty" jsonschema:"paths you changed, relative to the project folder"`
	AddCommits []string `json:"add_commits,omitempty" jsonschema:"repo@sha"`
	Note       string   `json:"note,omitempty" jsonschema:"appended to the log"`
}

func (s *server) updateTask(_ context.Context, req *mcp.CallToolRequest, in UpdateInput) (*mcp.CallToolResult, TaskResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, TaskResult{}, err
	}
	t, warns, err := tr.Update(tracker.UpdateInput{ID: in.ID, Status: in.Status, Title: in.Title, Priority: in.Priority,
		Spec: in.Spec, Plan: in.Plan, Summary: in.Summary, Jira: in.Jira, AddTags: in.AddTags, AddRepos: in.AddRepos,
		AddFiles: in.AddFiles, AddCommits: in.AddCommits, Note: in.Note}, caller(req, in.ClaimID, in.Force))
	if err != nil {
		return nil, TaskResult{}, err
	}
	return nil, TaskResult{Task: view(t), Warnings: warns}, nil
}

// DraftResult is draft_summary's output.
type DraftResult struct {
	Draft string `json:"draft"`
}

func (s *server) draftSummary(_ context.Context, _ *mcp.CallToolRequest, in IDInput) (*mcp.CallToolResult, DraftResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, DraftResult{}, err
	}
	d, err := tr.DraftSummary(in.ID)
	return nil, DraftResult{Draft: d}, err
}

// WhoInput is who_touches' input.
type WhoInput struct {
	PathOrRepo string `json:"path_or_repo" jsonschema:"file or folder path (relative to the project folder, or absolute) or repo name"`
}

// Claim is one claimed item in who_touches.
type Claim struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	ClaimedBy string   `json:"claimed_by"`
	ClaimedAt string   `json:"claimed_at"`
	Files     []string `json:"files"`
}

// WhoResult is who_touches' output.
type WhoResult struct {
	Claims []Claim `json:"claims"`
}

func (s *server) whoTouches(_ context.Context, _ *mcp.CallToolRequest, in WhoInput) (*mcp.CallToolResult, WhoResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, WhoResult{}, err
	}
	ts, err := tr.WhoTouches(in.PathOrRepo)
	if err != nil {
		return nil, WhoResult{}, err
	}
	out := WhoResult{Claims: []Claim{}}
	for _, t := range ts {
		files := t.Files
		if files == nil {
			files = []string{}
		}
		out.Claims = append(out.Claims, Claim{ID: t.ID, Title: t.Title, ClaimedBy: t.ClaimedBy, ClaimedAt: t.ClaimedAt, Files: files})
	}
	return nil, out, nil
}

// ProjectInput names an optional project.
type ProjectInput struct {
	Project string `json:"project,omitempty" jsonschema:"project key; default: the working folder's project, else all"`
}

// TagsResult is list_tags' output.
type TagsResult struct {
	Known []string       `json:"known"`
	InUse map[string]int `json:"in_use"`
}

func (s *server) listTags(_ context.Context, _ *mcp.CallToolRequest, in ProjectInput) (*mcp.CallToolResult, TagsResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, TagsResult{}, err
	}
	project, err := s.projectOrAll(tr, in.Project)
	if err != nil {
		return nil, TagsResult{}, err
	}
	known := append(append([]string{}, config.KindTags...), config.AreaTags...)
	seen := map[string]bool{}
	for _, t := range known {
		seen[t] = true
	}
	for _, k := range tr.Cfg.Keys() {
		if project != "" && k != project {
			continue
		}
		for _, t := range tr.Cfg.Projects[k].Tags {
			if !seen[t] {
				seen[t] = true
				known = append(known, t)
			}
		}
	}
	inUse, err := tr.Tags(project)
	if err != nil {
		return nil, TagsResult{}, err
	}
	return nil, TagsResult{Known: known, InUse: inUse}, nil
}

// PushInput is push_to_jira's input.
type PushInput struct {
	ID string `json:"id,omitempty" jsonschema:"item to push; omit to retry every pending push"`
}

// PushResult is push_to_jira's output.
type PushResult struct {
	Warnings []string `json:"warnings"`
}

func (s *server) pushToJira(_ context.Context, _ *mcp.CallToolRequest, in PushInput) (*mcp.CallToolResult, PushResult, error) {
	tr, err := s.tr()
	if err != nil {
		return nil, PushResult{}, err
	}
	var warns []string
	if in.ID != "" {
		warns, err = tr.Push(in.ID)
	} else {
		warns, err = tr.Sync()
	}
	if err != nil {
		return nil, PushResult{}, err
	}
	if warns == nil {
		warns = []string{}
	}
	sort.Strings(warns)
	return nil, PushResult{Warnings: warns}, nil
}
