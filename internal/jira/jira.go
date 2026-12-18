// Package jira pushes items one way to Jira Cloud (REST API v3, basic auth
// with email + API token). Claim fields, files and the log are never sent.
package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/Visal-Sok/task-tracker/internal/task"
)

// Client talks to one Jira Cloud site. Timeout bounds one whole Push (all
// its requests together); zero means 15s.
type Client struct {
	BaseURL, Email, Token string
	HTTP                  *http.Client
	Timeout               time.Duration
}

func (c Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// do sends a JSON request and decodes a JSON response into out (if non-nil).
func (c Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(c.BaseURL, "/")+path, body)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.Email, c.Token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet := data
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return fmt.Errorf("jira %s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("jira %s %s: bad response: %w", method, path, err)
		}
	}
	return nil
}

// notes is the body text before its first "## " section.
func notes(body string) string {
	var out []string
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "## ") {
			break
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// descriptionText is what an item shows in Jira: notes for tasks; Plan then
// Summary for epics. Never the log.
func descriptionText(t *task.Task) string {
	if t.Type != "epic" {
		return notes(t.Body)
	}
	var parts []string
	if p := t.Section("Plan"); p != "" {
		parts = append(parts, "Plan", p)
	}
	if s := t.Section("Summary"); s != "" {
		parts = append(parts, "Summary", s)
	}
	return strings.Join(parts, "\n")
}

// adf turns text into an Atlassian Document Format doc, one paragraph per
// non-empty line.
func adf(text string) map[string]any {
	content := []any{}
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		content = append(content, map[string]any{
			"type":    "paragraph",
			"content": []any{map[string]any{"type": "text", "text": l}},
		})
	}
	return map[string]any{"type": "doc", "version": 1, "content": content}
}

// Push creates the issue (no key yet) or updates it, then moves it to the
// mapped status. It sets t.JiraKey after a create.
func (c Client) Push(t *task.Task, parent *task.Task, p config.Project) error {
	if p.Jira == nil {
		return fmt.Errorf("project %s has no jira block", p.Key)
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	issueType, ok := p.Jira.IssueTypes[t.Type]
	if !ok || issueType == "" {
		return fmt.Errorf("no jira issue type for %s", t.Type)
	}
	fields := map[string]any{
		"summary":     t.Title,
		"description": adf(descriptionText(t)),
	}
	if t.JiraKey == "" {
		if t.Type == "subtask" && (parent == nil || parent.JiraKey == "") {
			return fmt.Errorf("parent %s not in Jira yet", t.Parent)
		}
		fields["project"] = map[string]any{"key": p.Jira.Project}
		fields["issuetype"] = map[string]any{"name": issueType}
		if parent != nil && parent.JiraKey != "" {
			fields["parent"] = map[string]any{"key": parent.JiraKey}
		}
		var created struct {
			Key string `json:"key"`
		}
		if err := c.do(ctx, "POST", "/rest/api/3/issue", map[string]any{"fields": fields}, &created); err != nil {
			return err
		}
		if created.Key == "" {
			return fmt.Errorf("jira create returned no key")
		}
		t.JiraKey = created.Key
	} else if err := c.do(ctx, "PUT", "/rest/api/3/issue/"+url.PathEscape(t.JiraKey), map[string]any{"fields": fields}, nil); err != nil {
		return err
	}
	return c.transition(ctx, t.JiraKey, p.Jira.StatusMap[t.Status])
}

// transition moves an issue to the status named target, unless it is
// already there. Empty target = nothing to do.
func (c Client) transition(ctx context.Context, key, target string) error {
	if target == "" {
		return nil
	}
	base := "/rest/api/3/issue/" + url.PathEscape(key)
	var issue struct {
		Fields struct {
			Status struct {
				Name string `json:"name"`
			} `json:"status"`
		} `json:"fields"`
	}
	if err := c.do(ctx, "GET", base+"?fields=status", nil, &issue); err != nil {
		return err
	}
	if strings.EqualFold(issue.Fields.Status.Name, target) {
		return nil
	}
	var ts struct {
		Transitions []struct {
			ID string `json:"id"`
			To struct {
				Name string `json:"name"`
			} `json:"to"`
		} `json:"transitions"`
	}
	if err := c.do(ctx, "GET", base+"/transitions", nil, &ts); err != nil {
		return err
	}
	for _, tr := range ts.Transitions {
		if strings.EqualFold(tr.To.Name, target) {
			return c.do(ctx, "POST", base+"/transitions", map[string]any{"transition": map[string]any{"id": tr.ID}}, nil)
		}
	}
	return fmt.Errorf("no transition to %q", target)
}
