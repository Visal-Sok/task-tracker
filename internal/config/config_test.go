package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeProject(t *testing.T, root, key, yaml string) {
	t.Helper()
	dir := filepath.Join(root, key)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRootUsesTTHome(t *testing.T) {
	t.Setenv("TT_HOME", "/x/y")
	if Root() != "/x/y" {
		t.Fatalf("Root() = %q", Root())
	}
	t.Setenv("TT_HOME", "")
	t.Setenv("HOME", "/home/u")
	if Root() != "/home/u/.task-tracker" {
		t.Fatalf("Root() = %q", Root())
	}
}

func TestLoadExpandsTilde(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", "/home/u")
	writeProject(t, root, "wms", "name: WMS\npaths: [~/wms]\njira:\n  project: WMS\n  issue_types: { epic: Epic, task: Task }\n  status_map: { done: Done }\ntags: [billing]\n")
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.Project("wms")
	if err != nil {
		t.Fatal(err)
	}
	if p.Key != "wms" || p.Name != "WMS" || len(p.Paths) != 1 || p.Paths[0] != "/home/u/wms" {
		t.Fatalf("project = %+v", p)
	}
	if p.Jira == nil || p.Jira.Project != "WMS" || p.Jira.IssueTypes["epic"] != "Epic" || p.Jira.StatusMap["done"] != "Done" {
		t.Fatalf("jira = %+v", p.Jira)
	}
	if _, err := c.Project("nope"); err == nil {
		t.Fatal("want error for unknown project")
	}
}

func TestLoadBrokenProjectYAMLNamesFile(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "bad", "paths: [unclosed\n")
	_, err := Load(root)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(root, "bad", "project.yaml")) {
		t.Fatalf("err = %v", err)
	}
}

func TestProjectForLongestMatch(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "a", "name: a\npaths: [/a]\n")
	writeProject(t, root, "ab", "name: ab\npaths: [/a/b]\n")
	c, _ := Load(root)
	for dir, want := range map[string]string{"/a": "a", "/a/x": "a", "/a/b": "ab", "/a/b/c/d": "ab"} {
		p, err := c.ProjectFor(dir)
		if err != nil || p.Key != want {
			t.Errorf("ProjectFor(%s) = %v, %v; want %s", dir, p.Key, err, want)
		}
	}
}

func TestProjectForNoMatch(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "a", "name: a\npaths: [/a]\n")
	c, _ := Load(root)
	_, err := c.ProjectFor("/z")
	if err == nil || err.Error() != "no project for /z; run tt init or pass -p" {
		t.Fatalf("err = %v", err)
	}
}

func TestProjectForPrefixIsNotMatch(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "b", "name: b\npaths: [/a/b]\n")
	c, _ := Load(root)
	if p, err := c.ProjectFor("/a/bc"); err == nil {
		t.Fatalf("/a/bc matched %s", p.Key)
	}
}

func TestRegisterDefaultsToBaseName(t *testing.T) {
	root := t.TempDir()
	p, err := Register(root, "/home/u/wms", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Key != "wms" {
		t.Fatalf("key = %s", p.Key)
	}
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.ProjectFor("/home/u/wms/gateway")
	if err != nil || got.Key != "wms" {
		t.Fatalf("ProjectFor = %v, %v", got.Key, err)
	}
	named, err := Register(root, "/home/u/other", "ocpp")
	if err != nil || named.Key != "ocpp" {
		t.Fatalf("named = %v, %v", named.Key, err)
	}
}

func TestRegisterCollision(t *testing.T) {
	root := t.TempDir()
	if _, err := Register(root, "/home/u/wms", ""); err != nil {
		t.Fatal(err)
	}
	_, err := Register(root, "/srv/wms", "")
	want := `project "wms" already exists for /home/u/wms; pass --name`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %s", err, want)
	}
}

func TestRegisterSamePathIdempotent(t *testing.T) {
	root := t.TempDir()
	a, err := Register(root, "/home/u/wms", "")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(root, "wms", "project.yaml"))
	b, err := Register(root, "/home/u/wms", "")
	if err != nil || a.Key != b.Key {
		t.Fatalf("second register: %v, %v", b.Key, err)
	}
	after, _ := os.ReadFile(filepath.Join(root, "wms", "project.yaml"))
	if string(before) != string(after) {
		t.Fatal("project.yaml changed on idempotent register")
	}
}

func TestRegisterRejectsBadKey(t *testing.T) {
	if _, err := Register(t.TempDir(), "/x", "Bad Key"); err == nil {
		t.Fatal("want error for invalid key")
	}
}

func TestCheckTags(t *testing.T) {
	p := Project{Tags: []string{"billing"}}
	known := p.KnownTags()
	warns, err := CheckTags([]string{"perf", "billing"}, known)
	if err != nil || len(warns) != 0 {
		t.Fatalf("known tags: %v, %v", warns, err)
	}
	warns, err = CheckTags([]string{"perfs"}, known)
	if err != nil || len(warns) != 1 || warns[0] != `unknown tag "perfs" (did you mean "perf"?)` {
		t.Fatalf("perfs: %v, %v", warns, err)
	}
	warns, _ = CheckTags([]string{"zzzzzzzz"}, known)
	if len(warns) != 1 || warns[0] != `unknown tag "zzzzzzzz"` {
		t.Fatalf("far tag: %v", warns)
	}
	if _, err := CheckTags([]string{"Bad Tag"}, known); err == nil {
		t.Fatal("want error for Bad Tag")
	}
}
