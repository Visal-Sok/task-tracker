package jira

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/Visal-Sok/task-tracker/internal/task"
)

type req struct {
	Method, Path string
	Body         map[string]any
	Auth         string
}

type fakeServer struct {
	mu       sync.Mutex
	reqs     []req
	status   string // current issue status name
	targets  []string
	failCode int
}

func (f *fakeServer) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body map[string]any
	data, _ := io.ReadAll(r.Body)
	json.Unmarshal(data, &body)
	user, pass, _ := r.BasicAuth()
	f.reqs = append(f.reqs, req{r.Method, r.URL.Path, body, user + ":" + pass})
	if f.failCode != 0 {
		w.WriteHeader(f.failCode)
		io.WriteString(w, `{"errorMessages":["`+strings.Repeat("x", 300)+`"]}`)
		return
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/rest/api/3/issue":
		w.WriteHeader(201)
		io.WriteString(w, `{"id":"1","key":"WMS-118"}`)
	case r.Method == "PUT":
		w.WriteHeader(204)
	case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/transitions"):
		var ts []map[string]any
		for i, n := range f.targets {
			ts = append(ts, map[string]any{"id": string(rune('1' + i)), "name": "Move to " + n, "to": map[string]any{"name": n}})
		}
		json.NewEncoder(w).Encode(map[string]any{"transitions": ts})
	case r.Method == "GET":
		json.NewEncoder(w).Encode(map[string]any{"fields": map[string]any{"status": map[string]any{"name": f.status}}})
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/transitions"):
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeServer) find(method, suffix string) []req {
	var out []req
	for _, r := range f.reqs {
		if r.Method == method && strings.HasSuffix(r.Path, suffix) {
			out = append(out, r)
		}
	}
	return out
}

func setup(t *testing.T) (Client, *fakeServer) {
	f := &fakeServer{status: "To Do", targets: []string{"In Progress", "Done"}}
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	return Client{BaseURL: srv.URL, Email: "me@example.com", Token: "tok"}, f
}

var proj = config.Project{Key: "wms", Jira: &config.JiraConfig{
	Project:    "WMS",
	IssueTypes: map[string]string{"epic": "Epic", "task": "Task", "subtask": "Subtask"},
	StatusMap:  map[string]string{"todo": "To Do", "doing": "In Progress", "done": "Done"},
}}

func fields(r req) map[string]any { return r.Body["fields"].(map[string]any) }

func TestCreateSetsKey(t *testing.T) {
	c, f := setup(t)
	tk := &task.Task{ID: "wms-2", Title: "Top-up job", Type: "task", Status: "todo",
		Body: "Line one.\n\nLine two.\n\n## Log\n- 2026-12-18 secret log (claude-abc123)\n", Files: []string{"secret/path.go"}, ClaimedBy: "claude-abc123"}
	if err := c.Push(tk, nil, proj); err != nil {
		t.Fatal(err)
	}
	if tk.JiraKey != "WMS-118" {
		t.Fatalf("key %q", tk.JiraKey)
	}
	posts := f.find("POST", "/rest/api/3/issue")
	if len(posts) != 1 {
		t.Fatalf("posts %v", f.reqs)
	}
	fs := fields(posts[0])
	if fs["summary"] != "Top-up job" || fs["project"].(map[string]any)["key"] != "WMS" || fs["issuetype"].(map[string]any)["name"] != "Task" {
		t.Fatalf("fields %v", fs)
	}
	if _, ok := fs["parent"]; ok {
		t.Fatal("parent set without a parent")
	}
	desc, _ := json.Marshal(fs["description"])
	if !strings.Contains(string(desc), "Line one.") || !strings.Contains(string(desc), "Line two.") || !strings.Contains(string(desc), `"type":"doc"`) {
		t.Fatalf("description %s", desc)
	}
	all, _ := json.Marshal(f.reqs)
	for _, secret := range []string{"secret log", "secret/path.go", "claude-abc123"} {
		if strings.Contains(string(all), secret) {
			t.Fatalf("sent %q", secret)
		}
	}
	if posts[0].Auth != "me@example.com:tok" {
		t.Fatalf("auth %q", posts[0].Auth)
	}
	if len(f.find("POST", "/transitions")) != 0 {
		t.Fatal("transitioned an issue already in To Do")
	}
}

func TestCreateEpicUsesEpicTypeAndSummary(t *testing.T) {
	c, f := setup(t)
	tk := &task.Task{ID: "wms-1", Title: "Pick zone", Type: "epic", Status: "todo",
		Body: "Notes not sent.\n\n## Plan\nStep one.\n\n## Summary\nShipped.\n\n## Log\n- x\n"}
	if err := c.Push(tk, nil, proj); err != nil {
		t.Fatal(err)
	}
	fs := fields(f.find("POST", "/rest/api/3/issue")[0])
	if fs["issuetype"].(map[string]any)["name"] != "Epic" {
		t.Fatalf("type %v", fs["issuetype"])
	}
	desc, _ := json.Marshal(fs["description"])
	s := string(desc)
	if !strings.Contains(s, "Step one.") || !strings.Contains(s, "Shipped.") || strings.Index(s, "Step one.") > strings.Index(s, "Shipped.") {
		t.Fatalf("description %s", s)
	}
}

func TestChildLinksParent(t *testing.T) {
	c, f := setup(t)
	parent := &task.Task{ID: "wms-1", Type: "epic", JiraKey: "WMS-100"}
	tk := &task.Task{ID: "wms-2", Title: "t", Type: "task", Status: "todo", Parent: "wms-1"}
	if err := c.Push(tk, parent, proj); err != nil {
		t.Fatal(err)
	}
	fs := fields(f.find("POST", "/rest/api/3/issue")[0])
	if fs["parent"].(map[string]any)["key"] != "WMS-100" {
		t.Fatalf("parent %v", fs["parent"])
	}
}

func TestTaskWithKeylessEpicPushedWithoutLink(t *testing.T) {
	c, f := setup(t)
	tk := &task.Task{ID: "wms-2", Title: "t", Type: "task", Status: "todo", Parent: "wms-1"}
	if err := c.Push(tk, &task.Task{ID: "wms-1", Type: "epic"}, proj); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields(f.find("POST", "/rest/api/3/issue")[0])["parent"]; ok {
		t.Fatal("linked to a keyless parent")
	}
}

func TestSubtaskWithoutParentKeyErrorsWithoutRequest(t *testing.T) {
	c, f := setup(t)
	tk := &task.Task{ID: "wms-3", Title: "s", Type: "subtask", Status: "todo", Parent: "wms-2"}
	err := c.Push(tk, &task.Task{ID: "wms-2", Type: "task"}, proj)
	if err == nil || err.Error() != "parent wms-2 not in Jira yet" {
		t.Fatalf("err %v", err)
	}
	if len(f.reqs) != 0 {
		t.Fatalf("requests %v", f.reqs)
	}
}

func TestUpdateExisting(t *testing.T) {
	c, f := setup(t)
	tk := &task.Task{ID: "wms-2", Title: "Renamed", Type: "task", Status: "todo", JiraKey: "WMS-5"}
	if err := c.Push(tk, nil, proj); err != nil {
		t.Fatal(err)
	}
	puts := f.find("PUT", "/rest/api/3/issue/WMS-5")
	if len(puts) != 1 || fields(puts[0])["summary"] != "Renamed" {
		t.Fatalf("puts %v", f.reqs)
	}
	if len(f.find("POST", "/rest/api/3/issue")) != 0 {
		t.Fatal("created instead of updating")
	}
}

func TestTransitionByTargetName(t *testing.T) {
	c, f := setup(t)
	tk := &task.Task{ID: "wms-2", Title: "t", Type: "task", Status: "done", JiraKey: "WMS-5"}
	f.targets = []string{"in progress", "DONE"}
	if err := c.Push(tk, nil, proj); err != nil {
		t.Fatal(err)
	}
	posts := f.find("POST", "/rest/api/3/issue/WMS-5/transitions")
	if len(posts) != 1 || posts[0].Body["transition"].(map[string]any)["id"] != "2" {
		t.Fatalf("transition posts %v", posts)
	}
}

func TestAlreadyInStatusSkipsTransition(t *testing.T) {
	c, f := setup(t)
	f.status = "In Progress"
	tk := &task.Task{ID: "wms-2", Title: "t", Type: "task", Status: "doing", JiraKey: "WMS-5"}
	if err := c.Push(tk, nil, proj); err != nil {
		t.Fatal(err)
	}
	if len(f.find("GET", "/transitions")) != 0 || len(f.find("POST", "/transitions")) != 0 {
		t.Fatalf("requests %v", f.reqs)
	}
}

func TestUnmappedStatusSkipsTransition(t *testing.T) {
	c, f := setup(t)
	tk := &task.Task{ID: "wms-2", Title: "t", Type: "task", Status: "parked", JiraKey: "WMS-5"}
	if err := c.Push(tk, nil, proj); err != nil {
		t.Fatal(err)
	}
	if len(f.find("GET", "/WMS-5")) != 0 {
		t.Fatalf("requests %v", f.reqs)
	}
}

func TestNoMatchingTransition(t *testing.T) {
	c, f := setup(t)
	f.targets = []string{"In Progress"}
	tk := &task.Task{ID: "wms-2", Title: "t", Type: "task", Status: "done", JiraKey: "WMS-5"}
	err := c.Push(tk, nil, proj)
	if err == nil || err.Error() != `no transition to "Done"` {
		t.Fatalf("err %v", err)
	}
}

func TestMissingIssueType(t *testing.T) {
	c, _ := setup(t)
	p := config.Project{Jira: &config.JiraConfig{Project: "WMS", IssueTypes: map[string]string{"task": "Task"}}}
	err := c.Push(&task.Task{ID: "wms-1", Type: "epic"}, nil, p)
	if err == nil || err.Error() != "no jira issue type for epic" {
		t.Fatalf("err %v", err)
	}
}

func TestServerErrorReturnsError(t *testing.T) {
	c, f := setup(t)
	f.failCode = 400
	tk := &task.Task{ID: "wms-2", Title: "t", Type: "task", Status: "todo"}
	err := c.Push(tk, nil, proj)
	if err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "errorMessages") {
		t.Fatalf("err %v", err)
	}
	if len(err.Error()) > 400 {
		t.Fatalf("error not truncated: %d bytes", len(err.Error()))
	}
	if tk.JiraKey != "" {
		t.Fatal("key set on failure")
	}
}

func TestUnreachableServerErrors(t *testing.T) {
	c := Client{BaseURL: "http://127.0.0.1:1", Email: "e", Token: "t"}
	if err := c.Push(&task.Task{ID: "wms-1", Title: "t", Type: "task", Status: "todo"}, nil, proj); err == nil {
		t.Fatal("want error")
	}
}

func TestLoadCredsFromFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("JIRA_BASE_URL", "")
	t.Setenv("JIRA_EMAIL", "")
	t.Setenv("JIRA_API_TOKEN", "")
	if _, err := LoadCreds(); err == nil || err.Error() != "jira credentials missing" {
		t.Fatalf("err %v", err)
	}
	os.MkdirAll(filepath.Join(home, ".config", "tt"), 0o700)
	os.WriteFile(filepath.Join(home, ".config", "tt", "credentials"),
		[]byte("# jira\nJIRA_BASE_URL=https://x.atlassian.net/\nJIRA_EMAIL = me@example.com\nJIRA_API_TOKEN=abc=def\n"), 0o600)
	c, err := LoadCreds()
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseURL != "https://x.atlassian.net" || c.Email != "me@example.com" || c.Token != "abc=def" {
		t.Fatalf("creds %+v", c)
	}
	t.Setenv("JIRA_EMAIL", "env@example.com")
	c, _ = LoadCreds()
	if c.Email != "env@example.com" {
		t.Fatalf("env should win: %+v", c)
	}
}

func TestPushHasOneDeadlineAcrossCalls(t *testing.T) {
	f := &fakeServer{status: "To Do", targets: []string{"Done"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		f.handler(w, r)
	}))
	t.Cleanup(srv.Close)
	c := Client{BaseURL: srv.URL, Email: "e", Token: "t", Timeout: 300 * time.Millisecond}
	err := c.Push(&task.Task{ID: "wms-2", Title: "t", Type: "task", Status: "done", JiraKey: "WMS-5"}, nil, proj)
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("err %v", err)
	}
}
