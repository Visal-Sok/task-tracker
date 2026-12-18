package jira

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// LoadCreds reads JIRA_BASE_URL, JIRA_EMAIL and JIRA_API_TOKEN from the
// environment, falling back per key to KEY=VALUE lines in
// ~/.config/tt/credentials.
func LoadCreds() (Client, error) {
	vals := map[string]string{}
	home, _ := os.UserHomeDir()
	if data, err := os.ReadFile(filepath.Join(home, ".config", "tt", "credentials")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if ok {
				vals[strings.TrimSpace(strings.TrimPrefix(k, "export "))] = strings.Trim(strings.TrimSpace(v), `"'`)
			}
		}
	}
	get := func(k string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return vals[k]
	}
	c := Client{
		BaseURL: strings.TrimSuffix(get("JIRA_BASE_URL"), "/"),
		Email:   get("JIRA_EMAIL"),
		Token:   get("JIRA_API_TOKEN"),
	}
	if c.BaseURL == "" || c.Email == "" || c.Token == "" {
		return Client{}, errors.New("jira credentials missing")
	}
	return c, nil
}
