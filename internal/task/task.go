// Package task defines the item file format: flat YAML front matter in a
// fixed field order, followed by a markdown body.
package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Task is one epic, task or subtask. Path is where it was read from and is
// never serialized.
type Task struct {
	ID          string   `yaml:"id"`
	Title       string   `yaml:"title"`
	Project     string   `yaml:"project"`
	Type        string   `yaml:"type"`
	Parent      string   `yaml:"parent"`
	Status      string   `yaml:"status"`
	ClaimedBy   string   `yaml:"claimed_by"`
	ClaimedAt   string   `yaml:"claimed_at"`
	Priority    string   `yaml:"priority"`
	Jira        bool     `yaml:"jira"`
	JiraKey     string   `yaml:"jira_key"`
	JiraPending bool     `yaml:"jira_pending"`
	Repos       []string `yaml:"repos"`
	Files       []string `yaml:"files"`
	Spec        string   `yaml:"spec"`
	Tags        []string `yaml:"tags"`
	Commits     []string `yaml:"commits"`
	Created     string   `yaml:"created"`
	Started     string   `yaml:"started"`
	Finished    string   `yaml:"finished"`
	Body        string   `yaml:"-"`
	Path        string   `yaml:"-"`
}

var (
	statuses = []string{"todo", "doing", "done", "parked", "dropped"}
	types    = []string{"epic", "task", "subtask"}
)

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ValidStatus reports whether s is one of the five statuses.
func ValidStatus(s string) bool { return contains(statuses, s) }

// ValidType reports whether s is epic, task or subtask.
func ValidType(s string) bool { return contains(types, s) }

// ValidParent reports whether an item of childType may sit under an item of
// parentType ("" = no parent).
func ValidParent(childType, parentType string) bool {
	switch childType {
	case "epic":
		return parentType == ""
	case "task":
		return parentType == "" || parentType == "epic"
	case "subtask":
		return parentType == "task"
	}
	return false
}

// Parse reads an item file.
func Parse(data []byte) (Task, error) {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return Task{}, errors.New("missing front matter")
	}
	rest := s[4:]
	var fm, body string
	if strings.HasPrefix(rest, "---\n") || rest == "---" {
		fm, body = "", strings.TrimPrefix(strings.TrimPrefix(rest, "---"), "\n")
	} else if i := strings.Index(rest, "\n---\n"); i >= 0 {
		fm, body = rest[:i], rest[i+5:]
	} else if strings.HasSuffix(rest, "\n---") {
		fm, body = strings.TrimSuffix(rest, "\n---"), ""
	} else {
		return Task{}, errors.New("unterminated front matter")
	}
	var t Task
	if err := yaml.Unmarshal([]byte(fm), &t); err != nil {
		return Task{}, fmt.Errorf("front matter: %w", err)
	}
	t.Body = strings.TrimLeft(body, "\n")
	for _, l := range []*[]string{&t.Repos, &t.Files, &t.Tags, &t.Commits} {
		if len(*l) == 0 {
			*l = nil
		}
	}
	return t, nil
}

// Marshal writes the item file: front matter in fixed order, one field per
// line, then the body.
func (t Task) Marshal() []byte {
	var b bytes.Buffer
	b.WriteString("---\n")
	str := func(k, v string) {
		if v == "" {
			fmt.Fprintf(&b, "%s:\n", k)
			return
		}
		fmt.Fprintf(&b, "%s: %s\n", k, scalar(v, false))
	}
	list := func(k string, vs []string) {
		items := make([]string, len(vs))
		for i, v := range vs {
			items[i] = scalar(v, true)
		}
		fmt.Fprintf(&b, "%s: [%s]\n", k, strings.Join(items, ", "))
	}
	boolean := func(k string, v bool) { fmt.Fprintf(&b, "%s: %t\n", k, v) }

	str("id", t.ID)
	str("title", t.Title)
	str("project", t.Project)
	str("type", t.Type)
	str("parent", t.Parent)
	str("status", t.Status)
	str("claimed_by", t.ClaimedBy)
	str("claimed_at", t.ClaimedAt)
	str("priority", t.Priority)
	boolean("jira", t.Jira)
	str("jira_key", t.JiraKey)
	boolean("jira_pending", t.JiraPending)
	list("repos", t.Repos)
	list("files", t.Files)
	str("spec", t.Spec)
	list("tags", t.Tags)
	list("commits", t.Commits)
	str("created", t.Created)
	str("started", t.Started)
	str("finished", t.Finished)
	b.WriteString("---\n")
	if t.Body != "" {
		b.WriteString("\n")
		b.WriteString(t.Body)
		if !strings.HasSuffix(t.Body, "\n") {
			b.WriteString("\n")
		}
	}
	return b.Bytes()
}

// scalar returns v as plain YAML when that reads back as the same string,
// else as a double-quoted (JSON-compatible) YAML string.
func scalar(v string, inFlow bool) string {
	if v != "" && !strings.ContainsAny(v, "\n\r\t\"'") && strings.TrimSpace(v) == v {
		if inFlow {
			var got struct{ K []string }
			if yaml.Unmarshal([]byte("k: ["+v+"]"), &got) == nil && len(got.K) == 1 && got.K[0] == v {
				return v
			}
		} else {
			var got struct{ K string }
			if yaml.Unmarshal([]byte("k: "+v), &got) == nil && got.K == v {
				return v
			}
		}
	}
	q, _ := json.Marshal(v)
	return string(q)
}

// Slug turns a title into a filename part: lowercase [a-z0-9-], at most 50
// characters, "task" when nothing is left.
func Slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	s := b.String()
	if len(s) > 50 {
		s = s[:50]
	}
	s = strings.Trim(s, "-")
	if s == "" {
		return "task"
	}
	return s
}

// sectionBounds returns the line range [start, end) of "## name" (heading
// line included), or -1 if absent.
func sectionBounds(lines []string, name string) (int, int) {
	for i, l := range lines {
		if strings.TrimRight(l, " ") == "## "+name {
			end := len(lines)
			for j := i + 1; j < len(lines); j++ {
				if strings.HasPrefix(lines[j], "## ") {
					end = j
					break
				}
			}
			return i, end
		}
	}
	return -1, -1
}

func bodyLines(body string) []string {
	if body == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(body, "\n"), "\n")
}

func joinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// Section returns the trimmed text of "## name", or "".
func (t Task) Section(name string) string {
	lines := bodyLines(t.Body)
	s, e := sectionBounds(lines, name)
	if s < 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(lines[s+1:e], "\n"))
}

// SetSection sets "## name" to text, replacing it if present. A new Plan
// goes before Summary or Log; a new Summary before Log; otherwise at the end.
func (t *Task) SetSection(name, text string) {
	lines := bodyLines(t.Body)
	block := []string{"## " + name}
	for _, l := range bodyLines(strings.TrimSpace(text) + "\n") {
		if strings.HasPrefix(l, "## ") {
			l = "#" + l // a "## " line would end the section; keep it as a sub-heading
		}
		block = append(block, l)
	}
	if s, e := sectionBounds(lines, name); s >= 0 {
		if e < len(lines) {
			block = append(block, "")
		}
		lines = append(append(append([]string{}, lines[:s]...), block...), lines[e:]...)
		t.Body = joinLines(lines)
		return
	}
	before := []string{"Log"}
	if name == "Plan" {
		before = []string{"Summary", "Log"}
	}
	at := -1
	for _, n := range before {
		if s, _ := sectionBounds(lines, n); s >= 0 {
			at = s
			break
		}
	}
	if at < 0 {
		t.Body = joinLines(appendBlock(lines, block))
		return
	}
	head := appendBlock(append([]string{}, lines[:at]...), append(block, ""))
	t.Body = joinLines(append(head, lines[at:]...))
}

// appendBlock appends block after lines, separated by one blank line.
func appendBlock(lines, block []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	return append(lines, block...)
}

// AppendLog adds "- date text (actor)" to the end of the Log section,
// creating the section if needed.
func (t *Task) AppendLog(date, text, actor string) {
	entry := fmt.Sprintf("- %s %s (%s)", date, text, actor)
	lines := bodyLines(t.Body)
	s, e := sectionBounds(lines, "Log")
	if s < 0 {
		t.Body = joinLines(appendBlock(lines, []string{"## Log", entry}))
		return
	}
	end := e
	for end > s+1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	out := append(append([]string{}, lines[:end]...), entry)
	if e < len(lines) {
		out = append(out, "")
	}
	t.Body = joinLines(append(out, lines[e:]...))
}

// Description is the free text before the first "## " section.
func (t Task) Description() string {
	lines := bodyLines(t.Body)
	for i, l := range lines {
		if strings.HasPrefix(l, "## ") {
			lines = lines[:i]
			break
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// Section is one "## name" block of the body.
type Section struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// Sections lists the body's "## " sections in order, Log left out.
func (t Task) Sections() []Section {
	var out []Section
	for _, l := range bodyLines(t.Body) {
		if name, ok := strings.CutPrefix(l, "## "); ok {
			name = strings.TrimSpace(name)
			if name != "Log" {
				out = append(out, Section{Name: name, Text: t.Section(name)})
			}
		}
	}
	return out
}

// LogEntry is one "- date text (actor)" line of the Log section.
type LogEntry struct {
	Date  string `json:"date"`
	Text  string `json:"text"`
	Actor string `json:"actor"`
}

var logLine = regexp.MustCompile(`(?s)^(\d{4}-\d{2}-\d{2}) (.*?)(?: \(([^()\s]+)\))?$`)

// LogEntries parses the Log section; indented lines continue the entry
// above, and a line that doesn't fit the pattern keeps its text only.
func (t Task) LogEntries() []LogEntry {
	var raw []string
	for _, l := range bodyLines(t.Section("Log")) {
		if rest, ok := strings.CutPrefix(l, "- "); ok {
			raw = append(raw, rest)
		} else if strings.TrimSpace(l) != "" && len(raw) > 0 {
			raw[len(raw)-1] += "\n" + strings.TrimSpace(l)
		}
	}
	out := make([]LogEntry, 0, len(raw))
	for _, r := range raw {
		if m := logLine.FindStringSubmatch(r); m != nil {
			out = append(out, LogEntry{Date: m[1], Text: m[2], Actor: m[3]})
		} else {
			out = append(out, LogEntry{Text: r})
		}
	}
	return out
}
