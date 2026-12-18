package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/tracker"
)

type env struct {
	t    *testing.T
	root string
	proj string // registered project folder, key "wms"
}

func newEnv(t *testing.T) *env {
	t.Helper()
	base := t.TempDir()
	t.Setenv("TT_HOME", filepath.Join(base, "data"))
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("JIRA_BASE_URL", "")
	t.Setenv("JIRA_EMAIL", "")
	t.Setenv("JIRA_API_TOKEN", "")
	proj := filepath.Join(base, "code", "wms")
	os.MkdirAll(filepath.Join(proj, "gateway"), 0o755)
	e := &env{t: t, root: filepath.Join(base, "data"), proj: proj}
	return e
}

func (e *env) run(cwd string, args ...string) (string, string, int) {
	e.t.Helper()
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb, cwd)
	return out.String(), errb.String(), code
}

func (e *env) ok(cwd string, args ...string) string {
	e.t.Helper()
	out, errs, code := e.run(cwd, args...)
	if code != 0 {
		e.t.Fatalf("tt %v: exit %d\nstdout: %s\nstderr: %s", args, code, out, errs)
	}
	return out
}

func (e *env) init() {
	e.t.Helper()
	e.ok(e.proj, "init")
}

func (e *env) tracker() *tracker.Tracker {
	cfg, err := config.Load(e.root)
	if err != nil {
		e.t.Fatal(err)
	}
	return &tracker.Tracker{Cfg: cfg, Store: store.Store{Root: e.root}}
}

func (e *env) setJira() {
	y := "name: wms\npaths: [" + e.proj + "]\njira:\n  project: WMS\n  issue_types: { epic: Epic, task: Task, subtask: Subtask }\n"
	os.WriteFile(filepath.Join(e.root, "wms", "project.yaml"), []byte(y), 0o644)
}

func TestUsage(t *testing.T) {
	e := newEnv(t)
	out, _, code := e.run(e.proj)
	if code != 0 || !strings.Contains(out, "usage: tt") {
		t.Fatalf("usage %d %q", code, out)
	}
	if _, _, code := e.run(e.proj, "bogus"); code == 0 {
		t.Fatal("unknown command should fail")
	}
}

func TestInitRegistersCwd(t *testing.T) {
	e := newEnv(t)
	out := e.ok(e.proj, "init")
	if strings.TrimSpace(out) != "wms" {
		t.Fatalf("init printed %q", out)
	}
	if _, err := os.Stat(filepath.Join(e.root, ".git")); err != nil {
		t.Fatal("data root not a git repo")
	}
	if _, err := os.Stat(filepath.Join(e.root, "wms", "project.yaml")); err != nil {
		t.Fatal("project.yaml missing")
	}
	other := filepath.Join(filepath.Dir(e.proj), "x", "wms")
	os.MkdirAll(other, 0o755)
	_, errs, code := e.run(other, "init")
	if code != 1 || !strings.Contains(errs, "pass --name") {
		t.Fatalf("collision: %d %q", code, errs)
	}
	if out := e.ok(other, "init", "--name", "wms2"); strings.TrimSpace(out) != "wms2" {
		t.Fatalf("named init %q", out)
	}
}

func TestAddInfersProjectFromSubfolder(t *testing.T) {
	e := newEnv(t)
	e.init()
	out := e.ok(filepath.Join(e.proj, "gateway"), "add", "Pick zone + top-ups", "--tag", "feature", "--priority", "high")
	if strings.TrimSpace(out) != "wms-1" {
		t.Fatalf("add printed %q", out)
	}
	got, err := e.tracker().Store.Get("wms-1")
	if err != nil || got.Priority != "high" || got.Tags[0] != "feature" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestAddOutsideProjectFails(t *testing.T) {
	e := newEnv(t)
	e.init()
	elsewhere := t.TempDir()
	_, errs, code := e.run(elsewhere, "add", "x")
	if code != 1 || !strings.Contains(errs, "no project for "+elsewhere+"; run tt init or pass -p") {
		t.Fatalf("%d %q", code, errs)
	}
	if out := e.ok(elsewhere, "add", "x", "-p", "wms"); strings.TrimSpace(out) != "wms-1" {
		t.Fatalf("with -p: %q", out)
	}
}

func TestAddUnderParent(t *testing.T) {
	e := newEnv(t)
	e.init()
	planFile := filepath.Join(t.TempDir(), "plan.md")
	os.WriteFile(planFile, []byte("Step 1.\nStep 2.\n"), 0o644)
	e.ok(e.proj, "add", "Epic", "--epic", "--plan-file", planFile)
	e.ok(e.proj, "add", "Task", "--parent", "wms-1")
	e.ok(e.proj, "add", "Sub", "--parent", "wms-2")
	tr := e.tracker()
	epic, kids, _ := tr.Get("wms-1")
	if epic.Type != "epic" || epic.Section("Plan") != "Step 1.\nStep 2." || len(kids) != 1 || kids[0].Type != "task" {
		t.Fatalf("epic %+v kids %v", epic, kids)
	}
	sub, _ := tr.Store.Get("wms-3")
	if sub.Type != "subtask" || sub.Parent != "wms-2" {
		t.Fatalf("sub %+v", sub)
	}
	_, errs, code := e.run(e.proj, "add", "bad", "--parent", "wms-3")
	if code != 1 || !strings.Contains(errs, "invalid parent") {
		t.Fatalf("%d %q", code, errs)
	}
}

func TestClaimPrintsID(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "x")
	out := e.ok(e.proj, "claim", "wms-1")
	if !regexp.MustCompile(`^you-[0-9a-f]{6}\n$`).MatchString(out) {
		t.Fatalf("claim printed %q", out)
	}
	e.ok(e.proj, "note", "wms-1", "own claim, no force needed")
	e.ok(e.proj, "done", "wms-1", "--commit", "wms-a@abc", "--commit", "wms-b@def")
	got, _ := e.tracker().Store.Get("wms-1")
	if got.Status != "done" || len(got.Commits) != 2 || got.ClaimedBy != "" {
		t.Fatalf("%+v", got)
	}
}

func TestDoneOnOthersClaimNeedsForce(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "x")
	id, _, err := e.tracker().Claim("wms-1", tracker.Caller{Name: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	_, errs, code := e.run(e.proj, "done", "wms-1")
	if code != 1 || !strings.Contains(errs, "claimed by "+id) {
		t.Fatalf("%d %q", code, errs)
	}
	e.ok(e.proj, "done", "wms-1", "--force")
	if got, _ := e.tracker().Store.Get("wms-1"); got.Status != "done" {
		t.Fatalf("status %s", got.Status)
	}
	e.ok(e.proj, "add", "y")
	e.tracker().Claim("wms-2", tracker.Caller{Name: "claude"})
	if _, _, code := e.run(e.proj, "release", "wms-2"); code != 1 {
		t.Fatal("release without force should fail")
	}
	e.ok(e.proj, "release", "wms-2", "--force")
}

func TestEpicDoneWithSummaryFileArchives(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Epic", "--epic")
	e.ok(e.proj, "add", "Task", "--parent", "wms-1")
	e.ok(e.proj, "done", "wms-2")
	_, errs, code := e.run(e.proj, "done", "wms-1")
	if code != 1 || !strings.Contains(errs, "epic needs a summary") {
		t.Fatalf("%d %q", code, errs)
	}
	sum := filepath.Join(t.TempDir(), "sum.md")
	os.WriteFile(sum, []byte("Shipped the epic.\n"), 0o644)
	e.ok(e.proj, "done", "wms-1", "--summary-file", sum)
	got, _ := e.tracker().Store.Get("wms-1")
	if !store.IsArchived(got) || got.Section("Summary") != "Shipped the epic." {
		t.Fatalf("%+v", got)
	}
	if out := e.ok(e.proj, "find", "shipped"); !strings.Contains(out, "wms-1") {
		t.Fatalf("find in archive: %q", out)
	}
	if out := e.ok(e.proj, "show", "wms-1"); !strings.Contains(out, "Shipped the epic.") || !strings.Contains(out, "wms-2") {
		t.Fatalf("show: %q", out)
	}
	if out := e.ok(e.proj, "ls"); strings.Contains(out, "wms-1") {
		t.Fatalf("ls shows archived by default: %q", out)
	}
	if out := e.ok(e.proj, "ls", "--archived"); !strings.Contains(out, "wms-1") {
		t.Fatalf("ls --archived: %q", out)
	}
}

func TestLsFormatAndFilters(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "First", "--tag", "bug")
	e.ok(e.proj, "add", "Second")
	claim := strings.TrimSpace(e.ok(e.proj, "claim", "wms-2"))
	out := e.ok(e.proj, "ls")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("ls %q", out)
	}
	if f := strings.Fields(lines[0]); strings.Join(f, " ") != "wms-1 task todo - First" {
		t.Fatalf("line %q", lines[0])
	}
	if f := strings.Fields(lines[1]); strings.Join(f, " ") != "wms-2 task doing "+claim+" Second" {
		t.Fatalf("line %q", lines[1])
	}
	if out := e.ok(e.proj, "ls", "-s", "doing"); strings.Contains(out, "wms-1") || !strings.Contains(out, "wms-2") {
		t.Fatalf("-s %q", out)
	}
	if out := e.ok(e.proj, "ls", "--tag", "bug"); !strings.Contains(out, "wms-1") || strings.Contains(out, "wms-2") {
		t.Fatalf("--tag %q", out)
	}
	if out := e.ok(e.proj, "ls", "--claimed"); strings.Contains(out, "wms-1") || !strings.Contains(out, "wms-2") {
		t.Fatalf("--claimed %q", out)
	}
	if out := e.ok(t.TempDir(), "ls"); !strings.Contains(out, "wms-1") {
		t.Fatalf("ls outside project should list all: %q", out)
	}
}

func TestEpicsShowsProgress(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Pick zone", "--epic")
	e.ok(e.proj, "add", "A", "--parent", "wms-1")
	e.ok(e.proj, "add", "B", "--parent", "wms-1")
	e.ok(e.proj, "done", "wms-2")
	out := e.ok(e.proj, "epics")
	if f := strings.Fields(out); strings.Join(f, " ") != "wms-1 todo 1/2 Pick zone" {
		t.Fatalf("epics %q", out)
	}
}

func TestWho(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "x")
	tr := e.tracker()
	id, _, _ := tr.Claim("wms-1", tracker.Caller{Name: "agy"})
	tr.Update(tracker.UpdateInput{ID: "wms-1", AddFiles: []string{"wms-warehouses/app/X.php"}}, tracker.Caller{ClaimID: id})
	out := e.ok(e.proj, "who", "wms-warehouses")
	if !strings.Contains(out, "wms-1") || !strings.Contains(out, id) {
		t.Fatalf("who %q", out)
	}
	if out := e.ok(e.proj, "who", "elsewhere"); strings.TrimSpace(out) != "" {
		t.Fatalf("who elsewhere %q", out)
	}
}

func TestTagsCounts(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "a", "--tag", "bug", "--tag", "ui")
	e.ok(e.proj, "add", "b", "--tag", "bug")
	out := e.ok(e.proj, "tags")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || strings.Join(strings.Fields(lines[0]), " ") != "bug 2" || strings.Join(strings.Fields(lines[1]), " ") != "ui 1" {
		t.Fatalf("tags %q", out)
	}
	_, errs, code := e.run(e.proj, "add", "c", "--tag", "perfs")
	if code != 0 || !strings.Contains(errs, `warning: unknown tag "perfs" (did you mean "perf"?)`) {
		t.Fatalf("%d %q", code, errs)
	}
}

func TestBoardGroupsByEpic(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Pick zone", "--epic")
	e.ok(e.proj, "add", "Todo task", "--parent", "wms-1")
	e.ok(e.proj, "add", "Doing task", "--parent", "wms-1")
	e.ok(e.proj, "add", "Loose", "--tag", "chore")
	e.ok(e.proj, "add", "Finished", "--parent", "wms-1")
	claim := strings.TrimSpace(e.ok(e.proj, "claim", "wms-3"))
	e.ok(e.proj, "done", "wms-5")
	out := e.ok(e.proj, "board")
	todo := strings.Index(out, "TODO")
	doing := strings.Index(out, "DOING")
	done := strings.Index(out, "DONE")
	if todo < 0 || doing < todo || done < doing {
		t.Fatalf("sections missing/out of order:\n%s", out)
	}
	sec := func(a, b int) string { return out[a:b] }
	if s := sec(todo, doing); !strings.Contains(s, "wms-1 Pick zone") || !strings.Contains(s, "wms-2 Todo task") || !strings.Contains(s, "(no epic)") || !strings.Contains(s, "wms-4 Loose") {
		t.Fatalf("todo section:\n%s", s)
	}
	if s := sec(doing, done); !strings.Contains(s, "wms-3 Doing task") || !strings.Contains(s, claim) {
		t.Fatalf("doing section:\n%s", s)
	}
	if s := out[done:]; !strings.Contains(s, "wms-5 Finished") {
		t.Fatalf("done section:\n%s", s)
	}
}

func TestSummaryPrintsDraft(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Epic", "--epic")
	e.ok(e.proj, "add", "A", "--parent", "wms-1")
	if out := e.ok(e.proj, "summary", "wms-1"); !strings.Contains(out, "- wms-2 todo A") {
		t.Fatalf("summary %q", out)
	}
}

func TestJiraNoCredsWarnsExitZero(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.setJira()
	out, errs, code := e.run(e.proj, "add", "flagged", "--jira")
	if code != 0 || strings.TrimSpace(out) != "wms-1" || !strings.Contains(errs, "warning: jira push failed: jira credentials missing") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if got, _ := e.tracker().Store.Get("wms-1"); !got.JiraPending {
		t.Fatal("not pending")
	}
	_, errs, code = e.run(e.proj, "sync")
	if code != 0 || !strings.Contains(errs, "jira credentials missing") {
		t.Fatalf("sync %d %q", code, errs)
	}
}

func TestImportCommand(t *testing.T) {
	e := newEnv(t)
	e.init()
	mem := filepath.Join(t.TempDir(), ".memory")
	os.MkdirAll(mem, 0o755)
	os.WriteFile(filepath.Join(mem, "HISTORY.md"), []byte("## CFS\n- [cfs storage](project_cfs.md) — stored\n"), 0o644)
	os.WriteFile(filepath.Join(mem, "MEMORY.md"), []byte("- In flight: [A](a.md) · [B](b.md)\n"), 0o644)
	args := []string{"import", "--history", filepath.Join(mem, "HISTORY.md"), "--memory", filepath.Join(mem, "MEMORY.md"), "-p", "wms"}
	out := e.ok(e.proj, append(args, "--dry-run")...)
	if !strings.Contains(out, "3 to import") {
		t.Fatalf("dry run %q", out)
	}
	if out := e.ok(e.proj, "ls", "--archived"); strings.TrimSpace(out) != "" {
		t.Fatalf("dry run wrote: %q", out)
	}
	out = e.ok(e.proj, args...)
	if !strings.Contains(out, "imported 3") {
		t.Fatalf("import %q", out)
	}
	got, _ := e.tracker().Store.Get("wms-1")
	if !strings.Contains(got.Body, "Memory note: "+filepath.Join(mem, "project_cfs.md")) || !store.IsArchived(got) {
		t.Fatalf("%+v", got)
	}
	if out := e.ok(e.proj, args...); !strings.Contains(out, "imported 0") {
		t.Fatalf("re-import %q", out)
	}
}

func TestStatusJSONSnapshot(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Pick zone", "--epic")
	e.ok(e.proj, "add", "Todo task", "--parent", "wms-1")
	e.ok(e.proj, "add", "Doing task", "--parent", "wms-1")
	e.ok(e.proj, "add", "Loose", "--tag", "chore")
	e.ok(e.proj, "add", "Finished", "--parent", "wms-1")
	claim := strings.TrimSpace(e.ok(e.proj, "claim", "wms-3"))
	e.ok(e.proj, "done", "wms-5")

	var s struct {
		Counts struct{ Todo, Doing int } `json:"counts"`
		Doing  []struct {
			ID, Project, Title, Epic, Path string
			EpicTitle                      string `json:"epic_title"`
			ClaimedBy                      string `json:"claimed_by"`
			ClaimedAt                      string `json:"claimed_at"`
		} `json:"doing"`
		Epics []struct {
			ID, Status          string
			Done, Total, Active int
		} `json:"epics"`
		Recent []struct{ ID, Finished, Epic string } `json:"recent"`
	}
	out := e.ok(e.proj, "status", "--json")
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("not json: %v\n%s", err, out)
	}
	if s.Counts.Todo != 2 || s.Counts.Doing != 1 { // wms-2, wms-4; epics are not counted
		t.Fatalf("counts %+v", s.Counts)
	}
	if len(s.Doing) != 1 || s.Doing[0].ID != "wms-3" || s.Doing[0].Epic != "wms-1" ||
		s.Doing[0].EpicTitle != "Pick zone" || s.Doing[0].ClaimedBy != claim ||
		s.Doing[0].ClaimedAt == "" || s.Doing[0].Project != "wms" || s.Doing[0].Path == "" {
		t.Fatalf("doing %+v", s.Doing)
	}
	if len(s.Epics) != 1 || s.Epics[0].ID != "wms-1" || s.Epics[0].Done != 1 || s.Epics[0].Total != 3 || s.Epics[0].Active != 1 {
		t.Fatalf("epics %+v", s.Epics)
	}
	if len(s.Recent) != 1 || s.Recent[0].ID != "wms-5" || s.Recent[0].Finished == "" || s.Recent[0].Epic != "wms-1" {
		t.Fatalf("recent %+v", s.Recent)
	}
}

func TestStatusAllIgnoresCwdProject(t *testing.T) {
	e := newEnv(t)
	e.init()
	other := filepath.Join(filepath.Dir(e.proj), "ocpp")
	os.MkdirAll(other, 0o755)
	e.ok(other, "init")
	e.ok(e.proj, "add", "W", "--tag", "chore")
	e.ok(other, "add", "O", "--tag", "chore")
	e.ok(e.proj, "claim", "wms-1")
	e.ok(other, "claim", "ocpp-1")
	if out := e.ok(e.proj, "status", "--json"); strings.Contains(out, `"ocpp-1"`) {
		t.Fatalf("cwd project should scope status:\n%s", out)
	}
	out := e.ok(e.proj, "status", "--json", "--all")
	if !strings.Contains(out, `"ocpp-1"`) || !strings.Contains(out, `"wms-1"`) {
		t.Fatalf("--all should list every project:\n%s", out)
	}
}

func TestStatusTextListsWorkInFlight(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Pick zone", "--epic")
	e.ok(e.proj, "add", "Doing task", "--parent", "wms-1")
	claim := strings.TrimSpace(e.ok(e.proj, "claim", "wms-2"))
	out := e.ok(e.proj, "status")
	if !strings.Contains(out, "wms-2") || !strings.Contains(out, claim) || !strings.Contains(out, "wms-1") || !strings.Contains(out, "0/1") {
		t.Fatalf("status text:\n%s", out)
	}
}

func TestStatusRecentIncludesClosedEpics(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Pick zone", "--epic")
	sum := filepath.Join(e.proj, "sum.md")
	os.WriteFile(sum, []byte("shipped"), 0o644)
	e.ok(e.proj, "done", "wms-1", "--summary-file", sum)
	out := e.ok(e.proj, "status", "--json")
	if !strings.Contains(out, `"recent": [`) || !strings.Contains(out[strings.Index(out, `"recent"`):], `"wms-1"`) {
		t.Fatalf("closed epic missing from recent:\n%s", out)
	}
}

type shownCard struct {
	ID, Type, Status, Title, Epic, Path, Description string
	EpicTitle                                        string `json:"epic_title"`
	ClaimedBy                                        string `json:"claimed_by"`
	Tags, Repos, Files, Commits                      []string
	Log                                              []struct{ Date, Text, Actor string }
	Sections                                         []struct{ Name, Text string }
	Progress                                         *struct{ Done, Total int }
	Children                                         []struct{ ID, Status, Title string }
}

func showJSON(t *testing.T, e *env, id string) shownCard {
	t.Helper()
	out := e.ok(e.proj, "show", id, "--json")
	var s shownCard
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("not json: %v\n%s", err, out)
	}
	return s
}

func TestShowJSONTaskCard(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Pick zone", "--epic")
	e.ok(e.proj, "add", "Zone API", "--parent", "wms-1", "--tag", "api")
	claim := strings.TrimSpace(e.ok(e.proj, "claim", "wms-2"))
	e.ok(e.proj, "note", "wms-2", "tried the cache first")
	s := showJSON(t, e, "wms-2")
	if s.ID != "wms-2" || s.Status != "doing" || s.Title != "Zone API" || s.Epic != "wms-1" ||
		s.EpicTitle != "Pick zone" || s.ClaimedBy != claim || s.Path == "" || len(s.Tags) != 1 || s.Tags[0] != "api" {
		t.Fatalf("card %+v", s)
	}
	if s.Repos == nil || s.Files == nil || s.Commits == nil || s.Children == nil {
		t.Fatalf("lists should be [] not null: %+v", s)
	}
	if s.Progress != nil {
		t.Fatalf("a task has no progress: %+v", s.Progress)
	}
	if len(s.Log) < 3 || s.Log[0].Text != "created" || s.Log[0].Actor != "you" ||
		!strings.Contains(s.Log[len(s.Log)-1].Text, "tried the cache first") {
		t.Fatalf("log %+v", s.Log)
	}
}

func TestShowJSONEpicListsTasks(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Pick zone", "--epic")
	e.ok(e.proj, "add", "One", "--parent", "wms-1")
	e.ok(e.proj, "add", "Two", "--parent", "wms-1")
	e.ok(e.proj, "done", "wms-3")
	s := showJSON(t, e, "wms-1")
	if s.Type != "epic" || s.Progress == nil || s.Progress.Done != 1 || s.Progress.Total != 2 {
		t.Fatalf("epic %+v progress %+v", s, s.Progress)
	}
	if len(s.Children) != 2 || s.Children[0].ID != "wms-2" || s.Children[1].Status != "done" {
		t.Fatalf("children %+v", s.Children)
	}
}

func TestShowWithoutJSONStillPrintsFile(t *testing.T) {
	e := newEnv(t)
	e.init()
	e.ok(e.proj, "add", "Loose", "--tag", "chore")
	if out := e.ok(e.proj, "show", "wms-1"); !strings.Contains(out, "id: wms-1") {
		t.Fatalf("plain show:\n%s", out)
	}
}
