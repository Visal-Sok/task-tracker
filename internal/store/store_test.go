package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Visal-Sok/task-tracker/internal/task"
)

func newStore(t *testing.T) Store {
	t.Helper()
	s := Store{Root: filepath.Join(t.TempDir(), "root")}
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	return s
}

func git(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func mk(id, title string) *task.Task {
	return &task.Task{ID: id, Title: title, Project: strings.Split(id, "-")[0], Type: "task", Status: "todo", Priority: "normal", Created: "2026-12-18"}
}

func writeRaw(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInitIdempotent(t *testing.T) {
	s := newStore(t)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	gi, _ := os.ReadFile(filepath.Join(s.Root, ".gitignore"))
	if strings.Count(string(gi), ".lock") != 1 {
		t.Fatalf(".gitignore = %q", gi)
	}
}

func TestAllSkipsBrokenFiles(t *testing.T) {
	s := newStore(t)
	if err := s.Write(mk("wms-1", "good")); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(s.Root, "wms", "tasks", "wms-2-bad.md")
	writeRaw(t, bad, "---\nid: [broken\n---\n")
	tasks, warns, err := s.All("wms")
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].ID != "wms-1" {
		t.Fatalf("tasks = %v", tasks)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], bad) {
		t.Fatalf("warnings = %v", warns)
	}
}

func TestAllIncludesArchive(t *testing.T) {
	s := newStore(t)
	s.Write(mk("wms-1", "open"))
	a := mk("wms-2", "old")
	writeRaw(t, filepath.Join(s.Root, "wms", "archive", "2026-11", "wms-2-old.md"), string(a.Marshal()))
	s.Write(mk("ocpp-1", "other project"))
	tasks, _, _ := s.All("wms")
	if len(tasks) != 2 {
		t.Fatalf("wms tasks = %d", len(tasks))
	}
	all, _, _ := s.All("")
	if len(all) != 3 {
		t.Fatalf("all tasks = %d", len(all))
	}
}

func TestGetDuplicateID(t *testing.T) {
	s := newStore(t)
	one := mk("wms-1", "one")
	s.Write(one)
	dup := filepath.Join(s.Root, "wms", "archive", "2026-11", "wms-1-copy.md")
	writeRaw(t, dup, string(one.Marshal()))
	_, err := s.Get("wms-1")
	if err == nil || !strings.Contains(err.Error(), one.Path) || !strings.Contains(err.Error(), dup) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Get("wms-99"); err == nil {
		t.Fatal("want not found error")
	}
}

func TestGetProjectWithDash(t *testing.T) {
	s := newStore(t)
	tk := mk("cycle-count-3", "x")
	tk.Project = "cycle-count"
	s.Write(tk)
	got, err := s.Get("cycle-count-3")
	if err != nil || got.Title != "x" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestNextIDCountsArchive(t *testing.T) {
	s := newStore(t)
	if id, _ := s.NextID("wms"); id != "wms-1" {
		t.Fatalf("empty project next = %s", id)
	}
	s.Write(mk("wms-3", "a"))
	writeRaw(t, filepath.Join(s.Root, "wms", "archive", "2026-11", "wms-9-x.md"), string(mk("wms-9", "x").Marshal()))
	if id, _ := s.NextID("wms"); id != "wms-10" {
		t.Fatalf("next = %s", id)
	}
}

func TestWriteAndCommit(t *testing.T) {
	s := newStore(t)
	tk := mk("wms-1", "Pick zone + top-ups")
	if err := s.Locked(func() error {
		if err := s.Write(tk); err != nil {
			return err
		}
		return s.Commit("wms-1: add")
	}); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(s.Root, "wms", "tasks", "wms-1-pick-zone-top-ups.md")
	if tk.Path != want {
		t.Fatalf("path = %s", tk.Path)
	}
	if msg := git(t, s.Root, "log", "-1", "--format=%s"); msg != "wms-1: add" {
		t.Fatalf("commit msg = %q", msg)
	}
	tk.Status = "doing"
	s.Write(tk)
	got, _ := s.Get("wms-1")
	if got.Status != "doing" || got.Path != want {
		t.Fatalf("rewrite in place failed: %+v", got)
	}
	if err := s.Commit("wms-1: update"); err != nil {
		t.Fatal(err)
	}
	if err := s.Commit("nothing"); err != nil {
		t.Fatalf("empty commit should succeed: %v", err)
	}
	if msg := git(t, s.Root, "log", "-1", "--format=%s"); msg != "wms-1: update" {
		t.Fatalf("empty commit made a commit: %q", msg)
	}
}

func TestCommitIncludesHandEdits(t *testing.T) {
	s := newStore(t)
	writeRaw(t, filepath.Join(s.Root, "wms", "tasks", "wms-5-hand.md"), string(mk("wms-5", "hand").Marshal()))
	s.Write(mk("wms-6", "tool"))
	s.Commit("wms-6: add")
	files := git(t, s.Root, "show", "--name-only", "--format=", "HEAD")
	if !strings.Contains(files, "wms-5-hand.md") || !strings.Contains(files, "wms-6-tool.md") {
		t.Fatalf("commit files = %s", files)
	}
	if st := git(t, s.Root, "status", "--porcelain"); st != "" {
		t.Fatalf("dirty after commit: %s", st)
	}
}

func TestMoveToArchive(t *testing.T) {
	s := newStore(t)
	tk := mk("wms-1", "epic")
	s.Write(tk)
	old := tk.Path
	tk.Status = "done"
	if err := s.MoveToArchive(tk, "2026-12"); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(s.Root, "wms", "archive", "2026-12", "wms-1-epic.md")
	if tk.Path != want {
		t.Fatalf("path = %s", tk.Path)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old file still there")
	}
	got, err := s.Get("wms-1")
	if err != nil || got.Path != want || got.Status != "done" {
		t.Fatalf("get after move: %+v %v", got, err)
	}
}

func TestLockedExcludes(t *testing.T) {
	s := newStore(t)
	other := Store{Root: s.Root}
	var second atomic.Bool
	done := make(chan struct{})
	err := s.Locked(func() error {
		go func() {
			other.Locked(func() error { second.Store(true); return nil })
			close(done)
		}()
		time.Sleep(150 * time.Millisecond)
		if second.Load() {
			t.Error("second lock ran while first held")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("second lock never ran")
	}
	if !second.Load() {
		t.Fatal("second lock did not run")
	}
}

func TestMatchFilters(t *testing.T) {
	yes, no := true, false
	tk := task.Task{ID: "wms-4", Project: "wms", Type: "task", Parent: "wms-1", Status: "doing", ClaimedBy: "claude-abc123",
		Tags: []string{"bug", "ui"}, Jira: true, Created: "2026-12-01", Started: "2026-12-10",
		Path: "/r/wms/tasks/wms-4-x.md"}
	match := []Filter{{}, {Project: "wms"}, {Status: "doing"}, {Type: "task"}, {Parent: "wms-1"}, {Tag: "ui"},
		{Claimed: &yes}, {Jira: &yes}, {Since: "2026-12-10"}, {Archived: &no}}
	miss := []Filter{{Project: "ocpp"}, {Status: "todo"}, {Type: "epic"}, {Parent: "wms-2"}, {Tag: "perf"},
		{Claimed: &no}, {Jira: &no}, {Since: "2026-12-11"}, {Archived: &yes}}
	for _, f := range match {
		if !Match(tk, f) {
			t.Errorf("should match %+v", f)
		}
	}
	for _, f := range miss {
		if Match(tk, f) {
			t.Errorf("should not match %+v", f)
		}
	}
	tk.Path = "/r/wms/archive/2026-12/wms-4-x.md"
	if !Match(tk, Filter{Archived: &yes}) {
		t.Error("archived path should match Archived=true")
	}
}

func TestSearchRanksTitleAboveBody(t *testing.T) {
	tasks := []task.Task{
		{ID: "wms-1", Title: "Other", Body: "mentions Picking here"},
		{ID: "wms-2", Title: "Picking zone", Body: ""},
		{ID: "wms-3", Title: "Nothing", Body: "none"},
		{ID: "wms-4", Title: "x", Tags: []string{"picking"}},
	}
	hits := Search(tasks, "PICKING")
	if len(hits) != 3 {
		t.Fatalf("hits = %+v", hits)
	}
	if hits[0].Task.ID != "wms-2" || hits[0].Score != 10 || hits[1].Task.ID != "wms-4" || hits[1].Score != 5 || hits[2].Task.ID != "wms-1" || hits[2].Score != 1 {
		t.Fatalf("order = %+v", hits)
	}
}

func TestGetRejectsPathLikeIDs(t *testing.T) {
	s := newStore(t)
	writeRaw(t, filepath.Join(filepath.Dir(s.Root), "x", "tasks", "x-1-evil.md"), string(mk("x-1", "evil").Marshal()))
	for _, id := range []string{"../x-1", "wms/../x-1", "WMS-1", "-1"} {
		if _, err := s.Get(id); err == nil || !strings.Contains(err.Error(), "bad id") {
			t.Errorf("Get(%q) err = %v", id, err)
		}
	}
}

func TestSearchTitleHitBeatsManyBodyHits(t *testing.T) {
	tasks := []task.Task{
		{ID: "wms-1", Title: "x", Body: strings.Repeat("odoo ", 11)},
		{ID: "wms-2", Title: "Odoo push"},
	}
	if hits := Search(tasks, "odoo"); hits[0].Task.ID != "wms-2" {
		t.Fatalf("order %+v", hits)
	}
}
