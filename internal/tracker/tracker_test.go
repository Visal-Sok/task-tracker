package tracker

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/task"
)

type fakeJira struct {
	mu    sync.Mutex
	fail  error
	calls []string
	n     int
}

func (f *fakeJira) Push(t *task.Task, parent *task.Task, p config.Project) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, t.ID)
	if f.fail != nil {
		return f.fail
	}
	if t.JiraKey == "" {
		f.n++
		t.JiraKey = "WMS-" + string(rune('0'+f.n))
	}
	return nil
}

var fixedNow = time.Date(2026, 12, 18, 9, 0, 0, 0, time.FixedZone("ICT", 7*3600))

func setup(t *testing.T) (*Tracker, *fakeJira) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "root")
	st := store.Store{Root: root}
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	write := func(key, y string) {
		os.MkdirAll(filepath.Join(root, key), 0o755)
		os.WriteFile(filepath.Join(root, key, "project.yaml"), []byte(y), 0o644)
	}
	write("wms", "name: WMS\npaths: [/w/wms]\njira:\n  project: WMS\n  issue_types: { epic: Epic, task: Task, subtask: Subtask }\n  status_map: { done: Done }\ntags: [billing]\n")
	write("loc", "name: loc\npaths: [/w/loc]\n")
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	fj := &fakeJira{}
	return newTracker(cfg, st, fj, 1), fj
}

func newTracker(cfg config.Config, st store.Store, p Pusher, seed int64) *Tracker {
	return &Tracker{Cfg: cfg, Store: st, Jira: p, Now: func() time.Time { return fixedNow }, Rand: rand.New(rand.NewSource(seed))}
}

func head(t *testing.T, root string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func lastCommit(t *testing.T, root string) string {
	out, _ := exec.Command("git", "-C", root, "log", "-1", "--format=%s").Output()
	return strings.TrimSpace(string(out))
}

func add(t *testing.T, tr *Tracker, in AddInput) task.Task {
	t.Helper()
	if in.Project == "" {
		in.Project = "wms"
	}
	tk, _, err := tr.Add(in, Caller{Name: "you"})
	if err != nil {
		t.Fatalf("add %q: %v", in.Title, err)
	}
	return tk
}

func str(s string) *string { return &s }

func TestAddHierarchy(t *testing.T) {
	tr, _ := setup(t)
	epic := add(t, tr, AddInput{Title: "Pick zone", Type: "epic", Plan: "Do it in steps."})
	tk := add(t, tr, AddInput{Title: "Top-up job", Parent: epic.ID})
	sub := add(t, tr, AddInput{Title: "Write migration", Parent: tk.ID})
	if epic.ID != "wms-1" || tk.ID != "wms-2" || sub.ID != "wms-3" {
		t.Fatalf("ids %s %s %s", epic.ID, tk.ID, sub.ID)
	}
	if tk.Type != "task" || sub.Type != "subtask" || sub.Parent != "wms-2" {
		t.Fatalf("types %s %s parent %s", tk.Type, sub.Type, sub.Parent)
	}
	if tk.Status != "todo" || tk.Priority != "normal" || tk.Created != "2026-12-18" {
		t.Fatalf("defaults %+v", tk)
	}
	if epic.Section("Plan") != "Do it in steps." || !strings.Contains(epic.Body, "- 2026-12-18 created (you)") {
		t.Fatalf("epic body %q", epic.Body)
	}
	if lastCommit(t, tr.Store.Root) != "wms-3: add" {
		t.Fatalf("commit %q", lastCommit(t, tr.Store.Root))
	}
	cases := []AddInput{
		{Title: "epic under task", Type: "epic", Parent: tk.ID},
		{Title: "subtask under epic", Type: "subtask", Parent: epic.ID},
		{Title: "orphan subtask", Type: "subtask"},
		{Title: "task under task", Type: "task", Parent: tk.ID},
		{Title: "missing parent", Parent: "wms-99"},
		{Title: "bad type", Type: "story"},
		{Title: "bad priority", Priority: "urgent"},
		{Title: ""},
	}
	before := head(t, tr.Store.Root)
	for _, c := range cases {
		c.Project = "wms"
		if _, _, err := tr.Add(c, Caller{Name: "you"}); err == nil {
			t.Errorf("%q: want error", c.Title)
		}
	}
	_, _, err := tr.Add(AddInput{Title: "x", Project: "wms", Type: "subtask", Parent: epic.ID}, Caller{})
	if err == nil || err.Error() != "invalid parent: subtask cannot be under epic" {
		t.Errorf("err = %v", err)
	}
	if _, _, err := tr.Add(AddInput{Title: "cross", Project: "loc", Parent: epic.ID}, Caller{}); err == nil {
		t.Error("cross-project parent should fail")
	}
	if head(t, tr.Store.Root) != before {
		t.Error("failed adds changed HEAD")
	}
}

func TestAddUnknownTagWarns(t *testing.T) {
	tr, _ := setup(t)
	tk, warns, err := tr.Add(AddInput{Title: "x", Project: "wms", Tags: []string{"perfs", "billing", "bug"}}, Caller{})
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) != 1 || warns[0] != `unknown tag "perfs" (did you mean "perf"?)` {
		t.Fatalf("warns %v", warns)
	}
	if len(tk.Tags) != 3 {
		t.Fatalf("tags %v", tk.Tags)
	}
	if _, _, err := tr.Add(AddInput{Title: "x", Project: "wms", Tags: []string{"Bad Tag"}}, Caller{}); err == nil {
		t.Fatal("bad tag should fail")
	}
}

func TestClaimSetsFieldsAndReturnsID(t *testing.T) {
	tr, _ := setup(t)
	tk := add(t, tr, AddInput{Title: "x"})
	id, _, err := tr.Claim(tk.ID, Caller{Name: "Claude"})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^claude-[0-9a-f]{6}$`).MatchString(id) {
		t.Fatalf("claim id %q", id)
	}
	got, _ := tr.Store.Get(tk.ID)
	if got.ClaimedBy != id || got.ClaimedAt != "2026-12-18T09:00:00+07:00" || got.Status != "doing" || got.Started != "2026-12-18" {
		t.Fatalf("after claim %+v", got)
	}
	if !strings.Contains(got.Body, "- 2026-12-18 claimed ("+id+")") {
		t.Fatalf("log %q", got.Body)
	}
	if lastCommit(t, tr.Store.Root) != tk.ID+": claim" {
		t.Fatalf("commit %q", lastCommit(t, tr.Store.Root))
	}
	long, _, _ := tr.Claim(add(t, tr, AddInput{Title: "y"}).ID, Caller{Name: "Some Very-Long Client Name"})
	if !regexp.MustCompile(`^someverylong-[0-9a-f]{6}$`).MatchString(long) {
		t.Fatalf("long name claim id %q", long)
	}
}

func TestClaimEpicRefused(t *testing.T) {
	tr, _ := setup(t)
	e := add(t, tr, AddInput{Title: "e", Type: "epic"})
	_, _, err := tr.Claim(e.ID, Caller{Name: "claude"})
	if err == nil || err.Error() != "epics are not claimed; claim one of its tasks" {
		t.Fatalf("err %v", err)
	}
}

func TestSecondClaimRefused(t *testing.T) {
	tr, _ := setup(t)
	tk := add(t, tr, AddInput{Title: "x"})
	id, _, _ := tr.Claim(tk.ID, Caller{Name: "claude"})
	before := head(t, tr.Store.Root)
	_, _, err := tr.Claim(tk.ID, Caller{Name: "agy"})
	want := "claimed by " + id + " since 2026-12-18T09:00:00+07:00"
	if err == nil || err.Error() != want {
		t.Fatalf("err %v, want %s", err, want)
	}
	if head(t, tr.Store.Root) != before {
		t.Fatal("refused claim committed")
	}
}

func TestForcedTakeoverLogged(t *testing.T) {
	tr, _ := setup(t)
	tk := add(t, tr, AddInput{Title: "x"})
	old, _, _ := tr.Claim(tk.ID, Caller{Name: "claude"})
	nu, _, err := tr.Claim(tk.ID, Caller{Name: "agy", Force: true})
	if err != nil || nu == old {
		t.Fatalf("takeover %s %v", nu, err)
	}
	got, _ := tr.Store.Get(tk.ID)
	if got.ClaimedBy != nu || !strings.Contains(got.Body, "claim taken over from "+old+" ("+nu+")") {
		t.Fatalf("after takeover %+v", got)
	}
}

func TestUpdateNeedsClaimID(t *testing.T) {
	tr, _ := setup(t)
	tk := add(t, tr, AddInput{Title: "x"})
	id, _, _ := tr.Claim(tk.ID, Caller{Name: "claude"})
	got, _ := tr.Store.Get(tk.ID)
	bytesBefore, _ := os.ReadFile(got.Path)
	headBefore := head(t, tr.Store.Root)
	for _, c := range []Caller{{Name: "agy"}, {Name: "agy", ClaimID: "agy-123456"}} {
		_, _, err := tr.Update(UpdateInput{ID: tk.ID, Note: "sneaky"}, c)
		if err == nil || !strings.HasPrefix(err.Error(), "claimed by "+id+" since ") {
			t.Fatalf("err %v", err)
		}
	}
	bytesAfter, _ := os.ReadFile(got.Path)
	if string(bytesBefore) != string(bytesAfter) || head(t, tr.Store.Root) != headBefore {
		t.Fatal("refused update changed something")
	}
	upd, _, err := tr.Update(UpdateInput{ID: tk.ID, Note: "progress", AddFiles: []string{"a/b.go"}}, Caller{Name: "claude", ClaimID: id})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(upd.Body, "- 2026-12-18 progress ("+id+")") || len(upd.Files) != 1 {
		t.Fatalf("update %+v", upd)
	}
	if _, _, err := tr.Update(UpdateInput{ID: tk.ID, Note: "lead"}, Caller{Name: "you", Force: true}); err != nil {
		t.Fatalf("forced update: %v", err)
	}
}

func TestDoneReleasesClaim(t *testing.T) {
	tr, _ := setup(t)
	tk := add(t, tr, AddInput{Title: "x"})
	id, _, _ := tr.Claim(tk.ID, Caller{Name: "claude"})
	got, _, err := tr.Update(UpdateInput{ID: tk.ID, Status: str("done"), AddCommits: []string{"wms-a@abc"}}, Caller{ClaimID: id})
	if err != nil {
		t.Fatal(err)
	}
	if got.ClaimedBy != "" || got.ClaimedAt != "" || got.Status != "done" || got.Finished != "2026-12-18" || got.Commits[0] != "wms-a@abc" {
		t.Fatalf("after done %+v", got)
	}
	if lastCommit(t, tr.Store.Root) != tk.ID+": done" {
		t.Fatalf("commit %q", lastCommit(t, tr.Store.Root))
	}
	if strings.Contains(got.Path, "/archive/") {
		t.Fatal("standalone done task should stay in tasks/")
	}
	if _, _, err := tr.Update(UpdateInput{ID: tk.ID, Status: str("closed")}, Caller{}); err == nil {
		t.Fatal("invalid status should fail")
	}
}

func TestReleaseBackToTodo(t *testing.T) {
	tr, _ := setup(t)
	tk := add(t, tr, AddInput{Title: "x"})
	id, _, _ := tr.Claim(tk.ID, Caller{Name: "claude"})
	if _, err := tr.Release(tk.ID, Caller{Name: "agy"}); err == nil {
		t.Fatal("release by other should fail")
	}
	if _, err := tr.Release(tk.ID, Caller{ClaimID: id}); err != nil {
		t.Fatal(err)
	}
	got, _ := tr.Store.Get(tk.ID)
	if got.ClaimedBy != "" || got.Status != "todo" {
		t.Fatalf("after release %+v", got)
	}
	id2, _, _ := tr.Claim(tk.ID, Caller{Name: "claude"})
	if _, err := tr.Release(tk.ID, Caller{Name: "you", Force: true}); err != nil || id2 == "" {
		t.Fatalf("forced release: %v", err)
	}
}

func TestParallelClaimsOneWinner(t *testing.T) {
	tr1, _ := setup(t)
	tk := add(t, tr1, AddInput{Title: "contended"})
	tr2 := newTracker(tr1.Cfg, store.Store{Root: tr1.Store.Root}, nil, 2)
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		for _, tr := range []*Tracker{tr1, tr2} {
			wg.Add(1)
			go func(tr *Tracker) {
				defer wg.Done()
				if _, _, err := tr.Claim(tk.ID, Caller{Name: "agent"}); err == nil {
					wins.Add(1)
				}
			}(tr)
		}
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("wins = %d", wins.Load())
	}
	got, _ := tr1.Store.Get(tk.ID)
	if strings.Count(got.Body, "claimed (") != 1 {
		t.Fatalf("log shows %d claims", strings.Count(got.Body, "claimed ("))
	}
}

func epicWithTasks(t *testing.T, tr *Tracker) (task.Task, []task.Task) {
	e := add(t, tr, AddInput{Title: "Epic", Type: "epic"})
	a := add(t, tr, AddInput{Title: "A", Parent: e.ID})
	b := add(t, tr, AddInput{Title: "B", Parent: e.ID})
	s := add(t, tr, AddInput{Title: "A1", Parent: a.ID})
	return e, []task.Task{a, b, s}
}

func TestProgress(t *testing.T) {
	tr, _ := setup(t)
	e := add(t, tr, AddInput{Title: "Epic", Type: "epic"})
	a := add(t, tr, AddInput{Title: "A", Parent: e.ID})
	b := add(t, tr, AddInput{Title: "B", Parent: e.ID})
	c := add(t, tr, AddInput{Title: "C", Parent: e.ID})
	add(t, tr, AddInput{Title: "sub", Parent: a.ID})
	tr.Update(UpdateInput{ID: a.ID, Status: str("done")}, Caller{})
	tr.Update(UpdateInput{ID: b.ID, Status: str("doing")}, Caller{})
	tr.Update(UpdateInput{ID: c.ID, Status: str("dropped")}, Caller{})
	done, total, err := tr.Progress(e.ID)
	if err != nil || done != 1 || total != 2 {
		t.Fatalf("progress %d/%d %v", done, total, err)
	}
}

func TestEpicDoneNeedsSummary(t *testing.T) {
	tr, _ := setup(t)
	e := add(t, tr, AddInput{Title: "Epic", Type: "epic"})
	before := head(t, tr.Store.Root)
	_, _, err := tr.Update(UpdateInput{ID: e.ID, Status: str("done")}, Caller{})
	if err == nil || err.Error() != "epic needs a summary" {
		t.Fatalf("err %v", err)
	}
	if head(t, tr.Store.Root) != before {
		t.Fatal("refused close committed")
	}
	if _, _, err := tr.Update(UpdateInput{ID: e.ID, Status: str("done"), Summary: str("  ")}, Caller{}); err == nil {
		t.Fatal("blank summary accepted")
	}
}

func TestEpicDoneRefusedWithOpenTasks(t *testing.T) {
	tr, _ := setup(t)
	e, kids := epicWithTasks(t, tr)
	tr.Update(UpdateInput{ID: kids[1].ID, Status: str("parked")}, Caller{})
	_, _, err := tr.Update(UpdateInput{ID: e.ID, Status: str("done"), Summary: str("Shipped.")}, Caller{})
	if err == nil || err.Error() != "open tasks: wms-2, wms-4" {
		t.Fatalf("err %v", err)
	}
	all, _, _ := tr.Store.All("wms")
	for _, x := range all {
		if store.IsArchived(x) {
			t.Fatalf("%s moved", x.ID)
		}
	}
	got, _ := tr.Store.Get(e.ID)
	if got.Section("Summary") != "" {
		t.Fatal("refused close wrote the summary")
	}
}

func TestEpicDoneArchivesDescendants(t *testing.T) {
	tr, _ := setup(t)
	e, kids := epicWithTasks(t, tr)
	for _, k := range []task.Task{kids[2], kids[0], kids[1]} {
		if _, _, err := tr.Update(UpdateInput{ID: k.ID, Status: str("done")}, Caller{}); err != nil {
			t.Fatal(err)
		}
	}
	got, _, err := tr.Update(UpdateInput{ID: e.ID, Status: str("done"), Summary: str("Shipped it.")}, Caller{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Section("Summary") != "Shipped it." || got.Finished != "2026-12-18" {
		t.Fatalf("epic %+v", got)
	}
	for _, id := range []string{e.ID, kids[0].ID, kids[1].ID, kids[2].ID} {
		x, err := tr.Store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(x.Path, filepath.Join("wms", "archive", "2026-12")) {
			t.Fatalf("%s at %s", id, x.Path)
		}
	}
	if _, kids2, err := tr.Get(e.ID); err != nil || len(kids2) != 2 {
		t.Fatalf("Get after archive: %v %v", kids2, err)
	}
	if lastCommit(t, tr.Store.Root) != e.ID+": done" {
		t.Fatalf("commit %q", lastCommit(t, tr.Store.Root))
	}
	if entries, _ := os.ReadDir(filepath.Join(tr.Store.Root, "wms", "tasks")); len(entries) != 0 {
		t.Fatalf("tasks/ not empty: %d", len(entries))
	}
}

func TestParkedEpicArchivesWithoutSummary(t *testing.T) {
	tr, _ := setup(t)
	e, _ := epicWithTasks(t, tr)
	if _, _, err := tr.Update(UpdateInput{ID: e.ID, Status: str("parked")}, Caller{}); err == nil {
		t.Fatal("parking with open tasks should fail")
	}
	e2 := add(t, tr, AddInput{Title: "Lonely", Type: "epic"})
	got, _, err := tr.Update(UpdateInput{ID: e2.ID, Status: str("parked")}, Caller{})
	if err != nil || !store.IsArchived(got) {
		t.Fatalf("parked epic %+v %v", got.Path, err)
	}
}

func TestDraftSummaryListsTasksAndCommits(t *testing.T) {
	tr, _ := setup(t)
	e, kids := epicWithTasks(t, tr)
	tr.Update(UpdateInput{ID: kids[0].ID, Status: str("done"), AddCommits: []string{"wms-warehouses@abc123"}, Note: "top-up job done"}, Caller{})
	d, err := tr.DraftSummary(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- wms-2 done A", "- wms-3 todo B", "  - wms-4 todo A1", "wms-warehouses@abc123", "top-up job done"} {
		if !strings.Contains(d, want) {
			t.Errorf("draft missing %q:\n%s", want, d)
		}
	}
	if _, err := tr.DraftSummary(kids[0].ID); err == nil {
		t.Error("draft of a task should fail")
	}
}

func TestWhoTouches(t *testing.T) {
	tr, _ := setup(t)
	a := add(t, tr, AddInput{Title: "A", Repos: []string{"wms-frontend"}})
	b := add(t, tr, AddInput{Title: "B"})
	unclaimed := add(t, tr, AddInput{Title: "C"})
	ida, _, _ := tr.Claim(a.ID, Caller{Name: "claude"})
	idb, _, _ := tr.Claim(b.ID, Caller{Name: "agy"})
	tr.Update(UpdateInput{ID: b.ID, AddFiles: []string{"wms-warehouses/app/Jobs/TopUp.php"}}, Caller{ClaimID: idb})
	tr.Update(UpdateInput{ID: unclaimed.ID, AddFiles: []string{"wms-warehouses/app/Jobs/Other.php"}}, Caller{})
	got, err := tr.WhoTouches("wms-warehouses/app")
	if err != nil || len(got) != 1 || got[0].ID != b.ID {
		t.Fatalf("by path: %v %v", got, err)
	}
	if got, _ := tr.WhoTouches("/w/wms/wms-warehouses/app/Jobs/TopUp.php"); len(got) != 1 || got[0].ID != b.ID {
		t.Fatalf("by absolute path: %v", got)
	}
	if got, _ := tr.WhoTouches("wms-frontend"); len(got) != 1 || got[0].ClaimedBy != ida {
		t.Fatalf("by repo: %v", got)
	}
	if got, _ := tr.WhoTouches("wms-warehouses/app/Jobs/TopUp.phpx"); len(got) != 0 {
		t.Fatalf("prefix should not match: %v", got)
	}
}

func TestTagsCounts(t *testing.T) {
	tr, _ := setup(t)
	add(t, tr, AddInput{Title: "a", Tags: []string{"bug", "ui"}})
	add(t, tr, AddInput{Title: "b", Tags: []string{"bug"}})
	m, err := tr.Tags("wms")
	if err != nil || m["bug"] != 2 || m["ui"] != 1 {
		t.Fatalf("tags %v %v", m, err)
	}
}

func TestArchiveStale(t *testing.T) {
	tr, _ := setup(t)
	old := add(t, tr, AddInput{Title: "old"})
	recent := add(t, tr, AddInput{Title: "recent"})
	e := add(t, tr, AddInput{Title: "e", Type: "epic"})
	child := add(t, tr, AddInput{Title: "child", Parent: e.ID})
	tr.Update(UpdateInput{ID: old.ID, Status: str("done")}, Caller{})
	tr.Update(UpdateInput{ID: recent.ID, Status: str("done")}, Caller{})
	tr.Update(UpdateInput{ID: child.ID, Status: str("done")}, Caller{})
	for _, id := range []string{old.ID, child.ID} {
		x, _ := tr.Store.Get(id)
		x.Finished = "2026-10-01"
		tr.Store.Write(&x)
	}
	n, err := tr.ArchiveStale("wms", 30*24*time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("archived %d %v", n, err)
	}
	x, _ := tr.Store.Get(old.ID)
	if !strings.Contains(x.Path, filepath.Join("archive", "2026-10")) {
		t.Fatalf("old at %s", x.Path)
	}
	for _, id := range []string{recent.ID, child.ID} {
		if y, _ := tr.Store.Get(id); store.IsArchived(y) {
			t.Fatalf("%s archived", id)
		}
	}
}

func TestJiraFailureKeepsLocalChange(t *testing.T) {
	tr, fj := setup(t)
	fj.fail = errors.New("connection refused")
	before := head(t, tr.Store.Root)
	tk, warns, err := tr.Add(AddInput{Title: "flagged", Project: "wms", Jira: true, Tags: []string{"bug"}}, Caller{})
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) != 1 || warns[0] != "jira push failed: connection refused" {
		t.Fatalf("warns %v", warns)
	}
	got, _ := tr.Store.Get(tk.ID)
	if !got.JiraPending || got.JiraKey != "" {
		t.Fatalf("after failed push %+v", got)
	}
	out, _ := exec.Command("git", "-C", tr.Store.Root, "rev-list", "--count", before+"..HEAD").Output()
	if strings.TrimSpace(string(out)) != "1" {
		t.Fatalf("commits = %s", out)
	}
	if st, _ := exec.Command("git", "-C", tr.Store.Root, "status", "--porcelain").Output(); len(st) != 0 {
		t.Fatalf("dirty: %s", st)
	}
}

func TestSyncClearsPending(t *testing.T) {
	tr, fj := setup(t)
	fj.fail = errors.New("down")
	tk, _, _ := tr.Add(AddInput{Title: "flagged", Project: "wms", Jira: true}, Caller{})
	fj.fail = nil
	warns, err := tr.Sync()
	if err != nil || len(warns) != 0 {
		t.Fatalf("sync %v %v", warns, err)
	}
	got, _ := tr.Store.Get(tk.ID)
	if got.JiraPending || got.JiraKey == "" {
		t.Fatalf("after sync %+v", got)
	}
	if _, err := tr.Push(tk.ID); err != nil {
		t.Fatal(err)
	}
}

func TestNoPushWithoutJiraBlockOrFlag(t *testing.T) {
	tr, fj := setup(t)
	tr.Add(AddInput{Title: "no block", Project: "loc", Jira: true}, Caller{})
	tr.Add(AddInput{Title: "no flag", Project: "wms"}, Caller{})
	if len(fj.calls) != 0 {
		t.Fatalf("pushed %v", fj.calls)
	}
	tr.Add(AddInput{Title: "yes", Project: "wms", Jira: true}, Caller{})
	if len(fj.calls) != 1 {
		t.Fatalf("calls %v", fj.calls)
	}
}

func TestTaskUnderKeylessEpicWarns(t *testing.T) {
	tr, _ := setup(t)
	e := add(t, tr, AddInput{Title: "local epic", Type: "epic"})
	_, warns, err := tr.Add(AddInput{Title: "t", Project: "wms", Parent: e.ID, Jira: true}, Caller{})
	if err != nil || len(warns) != 1 || warns[0] != "parent "+e.ID+" not in Jira yet; pushed without link" {
		t.Fatalf("warns %v %v", warns, err)
	}
}

func TestEpicSummaryWithSubHeadingsCloses(t *testing.T) {
	tr, _ := setup(t)
	e := add(t, tr, AddInput{Title: "Epic", Type: "epic"})
	got, _, err := tr.Update(UpdateInput{ID: e.ID, Status: str("done"), Summary: str("## What shipped\n- it\n\n## Follow-ups\n- none")}, Caller{})
	if err != nil || !strings.Contains(got.Section("Summary"), "### Follow-ups") {
		t.Fatalf("%v %q", err, got.Body)
	}
}

func TestCommitFailureIsWarningNotError(t *testing.T) {
	tr, _ := setup(t)
	tk := add(t, tr, AddInput{Title: "x"})
	lock := filepath.Join(tr.Store.Root, ".git", "index.lock")
	os.WriteFile(lock, nil, 0o644)
	id, warns, err := tr.Claim(tk.ID, Caller{Name: "claude"})
	if err != nil || id == "" {
		t.Fatalf("claim after write must succeed: %q %v", id, err)
	}
	if len(warns) != 1 || !strings.HasPrefix(warns[0], "saved; git commit failed:") {
		t.Fatalf("warns %v", warns)
	}
	if got, _ := tr.Store.Get(tk.ID); got.ClaimedBy != id {
		t.Fatalf("claim not on disk: %+v", got)
	}
	if w, err := tr.Release(tk.ID, Caller{ClaimID: id}); err != nil || len(w) != 1 {
		t.Fatalf("release %v %v", w, err)
	}
	os.Remove(lock)
	tr.Update(UpdateInput{ID: tk.ID, Note: "later"}, Caller{})
	if st, _ := exec.Command("git", "-C", tr.Store.Root, "status", "--porcelain").Output(); len(st) != 0 {
		t.Fatalf("next commit did not pick up the change: %s", st)
	}
}

func TestArchiveStaleKeepsTasksWithOpenSubtasks(t *testing.T) {
	tr, _ := setup(t)
	parent := add(t, tr, AddInput{Title: "parent"})
	add(t, tr, AddInput{Title: "open sub", Parent: parent.ID})
	tr.Update(UpdateInput{ID: parent.ID, Status: str("done")}, Caller{})
	x, _ := tr.Store.Get(parent.ID)
	x.Finished = "2026-10-01"
	tr.Store.Write(&x)
	if n, err := tr.ArchiveStale("wms", 30*24*time.Hour); err != nil || n != 0 {
		t.Fatalf("archived %d %v", n, err)
	}
}

type netErr struct{}

func (netErr) Error() string   { return "dial tcp: i/o timeout" }
func (netErr) Timeout() bool   { return true }
func (netErr) Temporary() bool { return true }

func TestSyncStopsAfterNetworkFailure(t *testing.T) {
	tr, fj := setup(t)
	fj.fail = errors.New("down")
	for _, title := range []string{"a", "b", "c"} {
		tr.Add(AddInput{Title: title, Project: "wms", Jira: true}, Caller{})
	}
	fj.calls = nil
	fj.fail = fmt.Errorf("post: %w", netErr{})
	warns, err := tr.Sync()
	if err != nil || len(fj.calls) != 1 {
		t.Fatalf("calls %v warns %v err %v", fj.calls, warns, err)
	}
	all, _, _ := tr.Store.All("wms")
	for _, x := range all {
		if !x.JiraPending {
			t.Fatalf("%s lost pending", x.ID)
		}
	}
}

func TestAddStandaloneTaskWarnsUnlessGeneric(t *testing.T) {
	tr, _ := setup(t)
	epic := add(t, tr, AddInput{Title: "e", Type: "epic"})
	cases := []struct {
		name string
		in   AddInput
		warn bool
	}{
		{"untagged standalone task warns", AddInput{Title: "a"}, true},
		{"feature-tagged standalone task warns", AddInput{Title: "b", Tags: []string{"feature", "billing"}}, true},
		{"bug fix may stand alone", AddInput{Title: "c", Tags: []string{"bug"}}, false},
		{"any generic tag is enough", AddInput{Title: "d", Tags: []string{"billing", "cleanup"}}, false},
		{"task under an epic is fine", AddInput{Title: "f", Parent: epic.ID}, false},
		{"epics never warn", AddInput{Title: "g", Type: "epic"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.in.Project = "wms"
			tk, warns, err := tr.Add(c.in, Caller{})
			if err != nil {
				t.Fatal(err)
			}
			want := tk.ID + " has no epic: put feature work under one (set parent), or tag it bug/chore/… if it's a standalone fix"
			got := false
			for _, w := range warns {
				if w == want {
					got = true
				}
			}
			if got != c.warn {
				t.Fatalf("warn=%v, want %v: %v", got, c.warn, warns)
			}
		})
	}
}
