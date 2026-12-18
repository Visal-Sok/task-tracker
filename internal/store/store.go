// Package store reads and writes item files under the data root. Nothing
// here touches anything outside Root.
package store

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Visal-Sok/task-tracker/internal/task"
)

// idRe is a valid id; checking it keeps an id from naming a path outside
// the data root.
var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*-[0-9]+$`)

// Store is the data root.
type Store struct {
	Root string
}

// projectDirs lists project folders: the given one, or every non-hidden
// folder in Root.
func (s Store) projectDirs(project string) ([]string, error) {
	if project != "" {
		return []string{filepath.Join(s.Root, project)}, nil
	}
	entries, err := os.ReadDir(s.Root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			dirs = append(dirs, filepath.Join(s.Root, e.Name()))
		}
	}
	return dirs, nil
}

// files lists every item file of a project folder: tasks/*.md and
// archive/**/*.md.
func files(dir string) ([]string, error) {
	var out []string
	tasks, err := filepath.Glob(filepath.Join(dir, "tasks", "*.md"))
	if err != nil {
		return nil, err
	}
	out = append(out, tasks...)
	archive := filepath.Join(dir, "archive")
	err = filepath.WalkDir(archive, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) && p == archive {
				return filepath.SkipDir
			}
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".md") {
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

// All reads every item of a project ("" = all projects), tasks and archive.
// Files that don't parse are skipped with a warning naming them.
func (s Store) All(project string) ([]task.Task, []string, error) {
	dirs, err := s.projectDirs(project)
	if err != nil {
		return nil, nil, err
	}
	var tasks []task.Task
	var warnings []string
	for _, dir := range dirs {
		paths, err := files(dir)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range paths {
			data, err := os.ReadFile(p)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("skipping %s: %v", p, err))
				continue
			}
			t, err := task.Parse(data)
			if err == nil && t.ID == "" {
				err = fmt.Errorf("no id")
			}
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("skipping %s: %v", p, err))
				continue
			}
			t.Path = p
			tasks = append(tasks, t)
		}
	}
	sort.SliceStable(tasks, func(i, j int) bool { return Less(tasks[i].ID, tasks[j].ID) })
	return tasks, warnings, nil
}

// SplitID splits "<project>-<n>" into project and n (n = -1 if malformed).
func SplitID(id string) (string, int) {
	i := strings.LastIndex(id, "-")
	if i <= 0 {
		return id, -1
	}
	n, err := strconv.Atoi(id[i+1:])
	if err != nil {
		return id[:i], -1
	}
	return id[:i], n
}

// Less orders ids by project, then number.
func Less(a, b string) bool {
	pa, na := SplitID(a)
	pb, nb := SplitID(b)
	if pa != pb {
		return pa < pb
	}
	return na < nb
}

// Get finds an item by id in its project's tasks and archive.
func (s Store) Get(id string) (task.Task, error) {
	project, n := SplitID(id)
	if n < 0 || !idRe.MatchString(id) {
		return task.Task{}, fmt.Errorf("bad id %q: want <project>-<n>", id)
	}
	tasks, _, err := s.All(project)
	if err != nil {
		return task.Task{}, err
	}
	var found []task.Task
	for _, t := range tasks {
		if t.ID == id {
			found = append(found, t)
		}
	}
	switch len(found) {
	case 0:
		return task.Task{}, fmt.Errorf("no item %s", id)
	case 1:
		return found[0], nil
	}
	paths := make([]string, len(found))
	for i, t := range found {
		paths[i] = t.Path
	}
	return task.Task{}, fmt.Errorf("duplicate id %s: %s", id, strings.Join(paths, ", "))
}

// NextID is the highest number used in the project (by id field or file
// name, tasks and archive) plus one.
func (s Store) NextID(project string) (string, error) {
	max := 0
	paths, err := files(filepath.Join(s.Root, project))
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	for _, p := range paths {
		name := strings.TrimSuffix(filepath.Base(p), ".md")
		if strings.HasPrefix(name, project+"-") {
			digits := strings.SplitN(name[len(project)+1:], "-", 2)[0]
			if n, err := strconv.Atoi(digits); err == nil && n > max {
				max = n
			}
		}
	}
	tasks, _, err := s.All(project)
	if err != nil {
		return "", err
	}
	for _, t := range tasks {
		if p, n := SplitID(t.ID); p == project && n > max {
			max = n
		}
	}
	return fmt.Sprintf("%s-%d", project, max+1), nil
}

// Write saves t: a new file under <project>/tasks/ when t.Path is empty,
// else in place. The caller holds the lock.
func (s Store) Write(t *task.Task) error {
	if t.Path == "" {
		t.Path = filepath.Join(s.Root, t.Project, "tasks", t.ID+"-"+task.Slug(t.Title)+".md")
	}
	return writeFile(t.Path, t.Marshal())
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tt-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// MoveToArchive writes t to <project>/archive/<month>/ and removes the old
// file. The caller holds the lock.
func (s Store) MoveToArchive(t *task.Task, month string) error {
	name := filepath.Base(t.Path)
	if t.Path == "" {
		name = t.ID + "-" + task.Slug(t.Title) + ".md"
	}
	dest := filepath.Join(s.Root, t.Project, "archive", month, name)
	if err := writeFile(dest, t.Marshal()); err != nil {
		return err
	}
	if t.Path != "" && t.Path != dest {
		if err := os.Remove(t.Path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	t.Path = dest
	return nil
}
