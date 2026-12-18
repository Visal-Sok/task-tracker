package store

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// git runs git -C <root>; it never runs anywhere else.
func (s Store) git(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", s.Root}, args...)...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

// Init creates the root, its git repo and a .gitignore holding .lock.
// Safe to run again.
func (s Store) Init() error {
	if err := os.MkdirAll(s.Root, 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(s.Root, ".git")); os.IsNotExist(err) {
		if _, err := s.git("init", "-q"); err != nil {
			return err
		}
	}
	gi := filepath.Join(s.Root, ".gitignore")
	data, err := os.ReadFile(gi)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) == ".lock" || strings.TrimSpace(l) == "/.lock" {
			return nil
		}
	}
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		data = append(data, '\n')
	}
	if err := os.WriteFile(gi, append(data, ".lock\n"...), 0o644); err != nil {
		return err
	}
	return s.Locked(func() error { return s.Commit("tt: init") })
}

// Commit stages everything in the root (hand edits included) and commits.
// Nothing to commit is success.
func (s Store) Commit(msg string) error {
	if _, err := s.git("add", "-A"); err != nil {
		return err
	}
	if _, err := s.git("diff", "--cached", "--quiet"); err == nil {
		return nil
	}
	args := []string{"-c", "commit.gpgsign=false"}
	if email, _ := s.git("config", "user.email"); strings.TrimSpace(email) == "" {
		args = append(args, "-c", "user.name=tt", "-c", "user.email=tt@localhost")
	}
	_, err := s.git(append(args, "commit", "-q", "--no-verify", "-m", msg)...)
	return err
}
