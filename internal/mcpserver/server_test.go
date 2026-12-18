package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/tracker"
)

type harness struct {
	t      *testing.T
	root   string
	server *mcp.Server
}

func newHarness(t *testing.T, cwd string) *harness {
	t.Helper()
	root := filepath.Join(t.TempDir(), "root")
	st := store.Store{Root: root}
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(root, "wms"), 0o755)
	os.WriteFile(filepath.Join(root, "wms", "project.yaml"), []byte("name: WMS\npaths: [/w/wms]\ntags: [billing, cfs]\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "ocpp"), 0o755)
	os.WriteFile(filepath.Join(root, "ocpp", "project.yaml"), []byte("name: OCPP\npaths: [/w/ocpp]\n"), 0o644)
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	tr := &tracker.Tracker{Cfg: cfg, Store: st}
	return &harness{t: t, root: root, server: New(tr, cwd)}
}

func (h *harness) client(name string) *mcp.ClientSession {
	h.t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := h.server.Connect(ctx, st, nil); err != nil {
		h.t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { cs.Close() })
	return cs
}

// call runs a tool and decodes its structured result into out (if non-nil).
// It returns the error text when the tool failed.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error %v", name, err)
	}
	if res.IsError {
		var texts []string
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				texts = append(texts, tc.Text)
			}
		}
		return strings.Join(texts, " ")
	}
	if out != nil {
		data, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s: decode %v: %s", name, err, data)
		}
	}
	return ""
}

func mustCall(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	if e := call(t, cs, name, args, out); e != "" {
		t.Fatalf("%s(%v): %s", name, args, e)
	}
}

type taskOut struct {
	Task struct {
		ID, Type, Parent, Status, Title, Path, Body string
		ClaimedBy                                   string `json:"claimed_by"`
		Tags, Files, Commits                        []string
	} `json:"task"`
	Warnings []string `json:"warnings"`
	ClaimID  string   `json:"claim_id"`
}

func TestToolsListed(t *testing.T) {
	h := newHarness(t, "/w/wms")
	res, err := h.client("claude").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"list_projects", "list_tasks", "get_task", "search_tasks", "create_task", "claim_task", "release_task", "update_task", "draft_summary", "who_touches", "list_tags", "push_to_jira"}
	if len(res.Tools) != len(want) {
		t.Fatalf("%d tools", len(res.Tools))
	}
	names := map[string]string{}
	for _, tool := range res.Tools {
		names[tool.Name] = tool.Description
	}
	for _, w := range want {
		if names[w] == "" {
			t.Errorf("missing or undescribed tool %s", w)
		}
	}
	if !strings.Contains(names["create_task"], "spike") || !strings.Contains(names["claim_task"], "claim id") {
		t.Errorf("descriptions lack workflow/tags:\n%s\n%s", names["create_task"], names["claim_task"])
	}
}

func TestListProjects(t *testing.T) {
	h := newHarness(t, "/w/wms")
	var out struct {
		Projects []struct {
			Key   string   `json:"key"`
			Name  string   `json:"name"`
			Paths []string `json:"paths"`
		} `json:"projects"`
	}
	mustCall(t, h.client("claude"), "list_projects", nil, &out)
	if len(out.Projects) != 2 || out.Projects[1].Key != "wms" || out.Projects[1].Paths[0] != "/w/wms" {
		t.Fatalf("%+v", out)
	}
}

func TestCreateThenSearch(t *testing.T) {
	h := newHarness(t, "/w/wms")
	cs := h.client("claude")
	var created taskOut
	mustCall(t, cs, "create_task", map[string]any{"title": "Pick zone top-ups", "tags": []string{"feature", "perfs"}, "body": "replenishment job"}, &created)
	if created.Task.ID != "wms-1" || len(created.Warnings) != 2 {
		t.Fatalf("%+v", created)
	}
	var hits struct {
		Hits []struct {
			ID    string `json:"id"`
			Score int    `json:"score"`
		} `json:"hits"`
	}
	mustCall(t, cs, "search_tasks", map[string]any{"query": "replenishment"}, &hits)
	if len(hits.Hits) != 1 || hits.Hits[0].ID != "wms-1" || hits.Hits[0].Score != 1 {
		t.Fatalf("%+v", hits)
	}
	var list struct {
		Tasks []struct {
			ID string `json:"id"`
		} `json:"tasks"`
	}
	mustCall(t, cs, "list_tasks", map[string]any{"status": "todo"}, &list)
	if len(list.Tasks) != 1 {
		t.Fatalf("%+v", list)
	}
	var got struct {
		Task     map[string]any   `json:"task"`
		Children []map[string]any `json:"children"`
	}
	mustCall(t, cs, "get_task", map[string]any{"id": "wms-1"}, &got)
	if got.Task["title"] != "Pick zone top-ups" {
		t.Fatalf("%+v", got)
	}
}

func TestClaimThenUpdateWithID(t *testing.T) {
	h := newHarness(t, "/w/wms")
	agy := h.client("agy")
	mustCall(t, agy, "create_task", map[string]any{"title": "x"}, nil)
	var claimed taskOut
	mustCall(t, agy, "claim_task", map[string]any{"id": "wms-1"}, &claimed)
	if !regexp.MustCompile(`^agy-[0-9a-f]{6}$`).MatchString(claimed.ClaimID) || claimed.Task.Status != "doing" {
		t.Fatalf("%+v", claimed)
	}
	var upd taskOut
	mustCall(t, agy, "update_task", map[string]any{"id": "wms-1", "claim_id": claimed.ClaimID, "note": "halfway", "add_files": []string{"a/b.go"}}, &upd)
	if !regexp.MustCompile(`- \d{4}-\d{2}-\d{2} halfway \(agy-[0-9a-f]{6}\)\n$`).MatchString(upd.Task.Body) {
		t.Fatalf("body %q", upd.Task.Body)
	}
	var rel taskOut
	mustCall(t, agy, "release_task", map[string]any{"id": "wms-1", "claim_id": claimed.ClaimID}, &rel)
	if rel.Task.Status != "todo" || rel.Task.ClaimedBy != "" {
		t.Fatalf("%+v", rel)
	}
}

func TestOtherClientRefused(t *testing.T) {
	h := newHarness(t, "/w/wms")
	agy, claude := h.client("agy"), h.client("claude")
	mustCall(t, agy, "create_task", map[string]any{"title": "x"}, nil)
	var claimed taskOut
	mustCall(t, agy, "claim_task", map[string]any{"id": "wms-1"}, &claimed)
	if e := call(t, claude, "update_task", map[string]any{"id": "wms-1", "note": "mine now"}, nil); !strings.Contains(e, "claimed by "+claimed.ClaimID) {
		t.Fatalf("error %q", e)
	}
	if e := call(t, claude, "claim_task", map[string]any{"id": "wms-1"}, nil); !strings.Contains(e, "claimed by") {
		t.Fatalf("error %q", e)
	}
	var taken taskOut
	mustCall(t, claude, "claim_task", map[string]any{"id": "wms-1", "force": true}, &taken)
	if !strings.HasPrefix(taken.ClaimID, "claude-") || !strings.Contains(taken.Task.Body, "claim taken over from "+claimed.ClaimID) {
		t.Fatalf("%+v", taken)
	}
}

func TestEpicCloseFlow(t *testing.T) {
	h := newHarness(t, "/w/wms")
	cs := h.client("claude")
	mustCall(t, cs, "create_task", map[string]any{"title": "Epic", "type": "epic", "plan": "Two tasks."}, nil)
	mustCall(t, cs, "create_task", map[string]any{"title": "A", "parent": "wms-1"}, nil)
	var c taskOut
	mustCall(t, cs, "claim_task", map[string]any{"id": "wms-2"}, &c)
	mustCall(t, cs, "update_task", map[string]any{"id": "wms-2", "claim_id": c.ClaimID, "status": "done", "add_commits": []string{"wms-x@abc"}}, nil)
	if e := call(t, cs, "update_task", map[string]any{"id": "wms-1", "status": "done"}, nil); !strings.Contains(e, "epic needs a summary") {
		t.Fatalf("error %q", e)
	}
	var d struct {
		Draft string `json:"draft"`
	}
	mustCall(t, cs, "draft_summary", map[string]any{"id": "wms-1"}, &d)
	if !strings.Contains(d.Draft, "wms-x@abc") {
		t.Fatalf("draft %q", d.Draft)
	}
	var done taskOut
	mustCall(t, cs, "update_task", map[string]any{"id": "wms-1", "status": "done", "summary": "Shipped A."}, &done)
	if !strings.Contains(done.Task.Path, "/archive/") {
		t.Fatalf("not archived: %s", done.Task.Path)
	}
	var list struct {
		Tasks []struct {
			ID       string `json:"id"`
			Progress string `json:"progress"`
		} `json:"tasks"`
	}
	mustCall(t, cs, "list_tasks", map[string]any{"type": "epic", "archived": true}, &list)
	if len(list.Tasks) != 1 || list.Tasks[0].Progress != "1/1" {
		t.Fatalf("%+v", list)
	}
}

func TestWhoTouches(t *testing.T) {
	h := newHarness(t, "/w/wms")
	cs := h.client("agy")
	mustCall(t, cs, "create_task", map[string]any{"title": "x"}, nil)
	var c taskOut
	mustCall(t, cs, "claim_task", map[string]any{"id": "wms-1"}, &c)
	mustCall(t, cs, "update_task", map[string]any{"id": "wms-1", "claim_id": c.ClaimID, "add_files": []string{"wms-warehouses/app/X.php"}}, nil)
	var out struct {
		Claims []struct {
			ID        string   `json:"id"`
			ClaimedBy string   `json:"claimed_by"`
			Files     []string `json:"files"`
		} `json:"claims"`
	}
	mustCall(t, h.client("claude"), "who_touches", map[string]any{"path_or_repo": "wms-warehouses"}, &out)
	if len(out.Claims) != 1 || out.Claims[0].ClaimedBy != c.ClaimID || out.Claims[0].Files[0] != "wms-warehouses/app/X.php" {
		t.Fatalf("%+v", out)
	}
}

func TestCreateProjectFromCwd(t *testing.T) {
	h := newHarness(t, "/w/ocpp/charger")
	cs := h.client("claude")
	var out taskOut
	mustCall(t, cs, "create_task", map[string]any{"title": "x"}, &out)
	if out.Task.ID != "ocpp-1" {
		t.Fatalf("%+v", out)
	}
	mustCall(t, cs, "create_task", map[string]any{"title": "y", "project": "wms"}, &out)
	if out.Task.ID != "wms-1" {
		t.Fatalf("%+v", out)
	}
	outside := newHarness(t, "/elsewhere")
	if e := call(t, outside.client("claude"), "create_task", map[string]any{"title": "x"}, nil); !strings.Contains(e, "no project for /elsewhere") {
		t.Fatalf("error %q", e)
	}
}

func TestListTagsIncludesProjectTags(t *testing.T) {
	h := newHarness(t, "/w/wms")
	cs := h.client("claude")
	mustCall(t, cs, "create_task", map[string]any{"title": "x", "tags": []string{"cfs", "bug"}}, nil)
	var out struct {
		Known []string       `json:"known"`
		InUse map[string]int `json:"in_use"`
	}
	mustCall(t, cs, "list_tags", nil, &out)
	joined := strings.Join(out.Known, ",")
	if !strings.Contains(joined, "billing") || !strings.Contains(joined, "feature") || out.InUse["cfs"] != 1 {
		t.Fatalf("%+v", out)
	}
}

func TestPushWithoutJiraBlockIsToolError(t *testing.T) {
	h := newHarness(t, "/w/wms")
	cs := h.client("claude")
	mustCall(t, cs, "create_task", map[string]any{"title": "x"}, nil)
	if e := call(t, cs, "push_to_jira", map[string]any{"id": "wms-1"}, nil); !strings.Contains(e, "no jira block") {
		t.Fatalf("error %q", e)
	}
	mustCall(t, cs, "push_to_jira", nil, nil)
}

func TestCreateTaskDescriptionPrefersEpics(t *testing.T) {
	h := newHarness(t, "/w/wms")
	cs := h.client("claude")
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "create_task" {
			continue
		}
		for _, want := range []string{"under an epic", "bug, hotfix, chore"} {
			if !strings.Contains(tool.Description, want) {
				t.Errorf("create_task description lacks %q:\n%s", want, tool.Description)
			}
		}
	}
	if ins := cs.InitializeResult().Instructions; !strings.Contains(ins, "under an epic") {
		t.Errorf("instructions lack the epic rule:\n%s", ins)
	}
}
