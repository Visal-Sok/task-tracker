package task

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func fullTask() Task {
	return Task{
		ID: "wms-42", Title: `Fix: "lock" #2 / ünïcode`, Project: "wms", Type: "task", Parent: "wms-40",
		Status: "doing", ClaimedBy: "claude-7f3a9c", ClaimedAt: "2026-12-12T09:14:00+07:00",
		Priority: "high", Jira: true, JiraKey: "WMS-118", JiraPending: true,
		Repos: []string{"wms-warehouses", "wms-frontend"}, Files: []string{"a/b.php", "c, d.go"},
		Spec: "pick-zone-spec.md", Tags: []string{"feature", "stock"}, Commits: []string{"wms-warehouses@abc123"},
		Created: "2026-12-10", Started: "2026-12-12", Finished: "2026-12-15",
		Body: "Free notes.\n\n## Log\n- 2026-12-12 claimed (claude-7f3a9c)\n",
	}
}

func TestRoundTrip(t *testing.T) {
	in := fullTask()
	out, err := Parse(in.Marshal())
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, in.Marshal())
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip mismatch\nin:  %#v\nout: %#v\nfile:\n%s", in, out, in.Marshal())
	}
}

func TestRoundTripEmptyFields(t *testing.T) {
	in := Task{ID: "tt-1", Title: "x", Project: "tt", Type: "epic", Status: "todo", Priority: "normal", Created: "2026-12-18"}
	out, err := Parse(in.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("mismatch\nin:  %#v\nout: %#v", in, out)
	}
}

func TestMarshalFieldOrderOneLinePerField(t *testing.T) {
	tk := fullTask()
	tk.ClaimedBy = ""
	tk.ClaimedAt = ""
	tk.Files = []string{"a", "b"}
	lines := strings.Split(string(tk.Marshal()), "\n")
	if lines[0] != "---" || lines[21] != "---" {
		t.Fatalf("front matter delimiters wrong:\n%s", tk.Marshal())
	}
	want := []string{"id", "title", "project", "type", "parent", "status", "claimed_by", "claimed_at", "priority", "jira", "jira_key", "jira_pending", "repos", "files", "spec", "tags", "commits", "created", "started", "finished"}
	for i, k := range want {
		if !strings.HasPrefix(lines[i+1], k+":") {
			t.Errorf("line %d = %q, want key %s", i+1, lines[i+1], k)
		}
	}
	if lines[14] != "files: [a, b]" {
		t.Errorf("files line = %q", lines[14])
	}
	if lines[7] != "claimed_by:" {
		t.Errorf("claimed_by line = %q", lines[7])
	}
	if lines[6] != "status: doing" {
		t.Errorf("status line = %q", lines[6])
	}
	if lines[18] != "created: 2026-12-10" || lines[20] != "finished: 2026-12-15" || lines[10] != "jira: true" {
		t.Errorf("dates/bools should be plain: %q %q %q", lines[18], lines[20], lines[10])
	}
}

func TestClaimedAtPlain(t *testing.T) {
	tk := fullTask()
	if !strings.Contains(string(tk.Marshal()), "\nclaimed_at: 2026-12-12T09:14:00+07:00\n") {
		t.Errorf("claimed_at should be plain:\n%s", tk.Marshal())
	}
}

func TestParseMissingFrontMatter(t *testing.T) {
	if _, err := Parse([]byte("just text\n")); err == nil {
		t.Fatal("want error for missing front matter")
	}
	if _, err := Parse([]byte("---\nid: x\nno end\n")); err == nil {
		t.Fatal("want error for unterminated front matter")
	}
}

func TestParseBrokenYAML(t *testing.T) {
	if _, err := Parse([]byte("---\nid: [unclosed\n---\n")); err == nil {
		t.Fatal("want error for broken yaml")
	}
}

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"Pick zone + top-ups": "pick-zone-top-ups",
		"!!!":                 "task",
		"Fix: \"lock\" #2":    "fix-lock-2",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	re := regexp.MustCompile(`^[a-z0-9-]+$`)
	long := Slug(strings.Repeat("abcdefghi ", 20))
	if len(long) > 50 || !re.MatchString(long) || strings.HasSuffix(long, "-") {
		t.Errorf("long slug %q", long)
	}
	if s := Slug("ünïcode Ärger"); !re.MatchString(s) {
		t.Errorf("unicode slug %q", s)
	}
}

func TestAppendLogCreatesSection(t *testing.T) {
	tk := Task{Body: "Some notes.\n"}
	tk.AppendLog("2026-12-18", "claimed", "claude-abc123")
	tk.AppendLog("2026-12-18", "done", "you")
	want := "Some notes.\n\n## Log\n- 2026-12-18 claimed (claude-abc123)\n- 2026-12-18 done (you)\n"
	if tk.Body != want {
		t.Fatalf("body = %q, want %q", tk.Body, want)
	}
	empty := Task{}
	empty.AppendLog("2026-12-18", "created", "you")
	if empty.Body != "## Log\n- 2026-12-18 created (you)\n" {
		t.Fatalf("empty body = %q", empty.Body)
	}
}

func TestSetSectionBeforeLog(t *testing.T) {
	tk := Task{Body: "Notes.\n\n## Log\n- 2026-12-18 created (you)\n"}
	tk.SetSection("Summary", "Shipped it.")
	want := "Notes.\n\n## Summary\nShipped it.\n\n## Log\n- 2026-12-18 created (you)\n"
	if tk.Body != want {
		t.Fatalf("body = %q, want %q", tk.Body, want)
	}
	if got := tk.Section("Summary"); got != "Shipped it." {
		t.Fatalf("Section = %q", got)
	}
	tk.SetSection("Summary", "Shipped it, really.\nTwo lines.")
	want = "Notes.\n\n## Summary\nShipped it, really.\nTwo lines.\n\n## Log\n- 2026-12-18 created (you)\n"
	if tk.Body != want {
		t.Fatalf("replaced body = %q, want %q", tk.Body, want)
	}
	tk.SetSection("Plan", "Step one.")
	if !strings.Contains(tk.Body, "## Plan\nStep one.\n\n## Summary") {
		t.Fatalf("plan should land before summary: %q", tk.Body)
	}
	if tk.Section("Missing") != "" {
		t.Fatal("missing section should be empty")
	}
	noLog := Task{}
	noLog.SetSection("Plan", "p")
	if noLog.Body != "## Plan\np\n" {
		t.Fatalf("no-log body = %q", noLog.Body)
	}
}

func TestValidParent(t *testing.T) {
	ok := [][2]string{{"task", ""}, {"task", "epic"}, {"subtask", "task"}, {"epic", ""}}
	bad := [][2]string{{"epic", "epic"}, {"subtask", "epic"}, {"subtask", ""}, {"task", "task"}, {"epic", "task"}}
	for _, c := range ok {
		if !ValidParent(c[0], c[1]) {
			t.Errorf("ValidParent(%q,%q) = false", c[0], c[1])
		}
	}
	for _, c := range bad {
		if ValidParent(c[0], c[1]) {
			t.Errorf("ValidParent(%q,%q) = true", c[0], c[1])
		}
	}
}

func TestValidStatusAndType(t *testing.T) {
	for _, s := range []string{"todo", "doing", "done", "parked", "dropped"} {
		if !ValidStatus(s) {
			t.Errorf("%s should be valid", s)
		}
	}
	if ValidStatus("closed") || ValidType("story") || !ValidType("subtask") {
		t.Error("status/type validation wrong")
	}
}

func TestSetSectionDemotesSubHeadings(t *testing.T) {
	tk := Task{Body: "## Log\n- x\n"}
	tk.SetSection("Summary", "## What shipped\n- the thing\n\n## Follow-ups\n- none")
	got := tk.Section("Summary")
	if !strings.Contains(got, "### What shipped") || !strings.Contains(got, "### Follow-ups\n- none") {
		t.Fatalf("summary %q\nbody %q", got, tk.Body)
	}
	if tk.Section("Log") != "- x" {
		t.Fatalf("log damaged: %q", tk.Body)
	}
}

func TestDescriptionIsTextBeforeFirstSection(t *testing.T) {
	tk := Task{Body: "\nWhy we need it.\nSecond line.\n\n## Plan\n- step\n\n## Log\n- 2026-12-18 created (you)\n"}
	if got := tk.Description(); got != "Why we need it.\nSecond line." {
		t.Fatalf("description %q", got)
	}
	if got := (Task{Body: "## Log\n- 2026-12-18 created (you)\n"}).Description(); got != "" {
		t.Fatalf("no description expected, got %q", got)
	}
}

func TestSectionsListsEverySectionButLog(t *testing.T) {
	tk := Task{Body: "Intro\n\n## Plan\n- a\n\n## Summary\nShipped.\n\n## Log\n- 2026-12-18 created (you)\n"}
	want := []Section{{Name: "Plan", Text: "- a"}, {Name: "Summary", Text: "Shipped."}}
	if got := tk.Sections(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sections %+v", got)
	}
}

func TestLogEntriesSplitDateTextActor(t *testing.T) {
	tk := Task{Body: "## Log\n- 2026-12-18 created (you)\n- 2026-12-19 note: tried (a) first\n  more detail (claude-code-a1b2c3)\n- odd line\n"}
	want := []LogEntry{
		{Date: "2026-12-18", Text: "created", Actor: "you"},
		{Date: "2026-12-19", Text: "note: tried (a) first\nmore detail", Actor: "claude-code-a1b2c3"},
		{Text: "odd line"},
	}
	if got := tk.LogEntries(); !reflect.DeepEqual(got, want) {
		t.Fatalf("log %+v", got)
	}
}
