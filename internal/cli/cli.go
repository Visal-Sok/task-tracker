// Package cli is the tt command line. It acts as "you"; changing an item
// someone else has claimed needs --force.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Visal-Sok/task-tracker/internal/importer"
	"github.com/Visal-Sok/task-tracker/internal/jira"
	"github.com/Visal-Sok/task-tracker/internal/mcpserver"
	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/task"
	"github.com/Visal-Sok/task-tracker/internal/tracker"
)

const usage = `usage: tt <command> [args]

  init [--name key]                 register this folder as a project
  add "title" [-p key] [--epic | --parent id] [--type t] [--jira] [--tag x]...
      [--repo r]... [--priority low|normal|high] [--spec f] [--plan-file f] [--body text]
  claim <id> [--force]              claim a task (prints the claim id); start = claim
  release <id> [--force]            release a claim, back to todo
  done <id> [--commit repo@sha]... [--summary-file f] [--force]
  park <id> [--force]   drop <id> [--force]   note <id> "text" [--force]
  ls [-p] [-s status] [--type] [--parent] [--tag] [--claimed] [--jira] [--since date] [--archived]
  epics [-p] [--archived]           epics with done/total progress
  who <path|repo>                   which claim touches this path or repo
  tags [-p]                         tags in use with counts
  find "text" [-p]                  search titles, tags and bodies, archive included
  show <id> [--json]                print an item and its children (--json: a card for progress views)
  board [-p]                        todo / doing / done by epic
  status [-p | --all] [--json]      work in flight and open epics (--json: full snapshot)
  summary <epic>                    draft a summary from the epic's tasks
  archive [-p] [--days 30]          archive standalone done tasks older than N days
  push <id>   sync                  push one item to Jira / retry pending pushes
  mcp                               run the MCP server on stdio
  import --history f --memory f -p key [--notes dir] [--dry-run]
`

// app holds what one Run needs.
type app struct {
	out, errw io.Writer
	cwd       string
	root      string
	cfg       config.Config
	tr        *tracker.Tracker
}

// errPusher stands in for Jira when credentials are missing.
type errPusher struct{ err error }

func (p errPusher) Push(*task.Task, *task.Task, config.Project) error { return p.err }

// Run executes one tt command and returns its exit code.
func Run(args []string, stdout, stderr io.Writer, cwd string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	a := &app{out: stdout, errw: stderr, cwd: filepath.Clean(cwd), root: config.Root()}
	if err := a.dispatch(args[0], args[1:]); err != nil {
		fmt.Fprintf(stderr, "tt: %v\n", err)
		return 1
	}
	return 0
}

func (a *app) load() error {
	cfg, err := config.Load(a.root)
	if err != nil {
		return err
	}
	a.cfg = cfg
	var pusher tracker.Pusher
	if c, err := jira.LoadCreds(); err != nil {
		pusher = errPusher{err}
	} else {
		pusher = c
	}
	a.tr = &tracker.Tracker{Cfg: cfg, Store: store.Store{Root: a.root}, Jira: pusher}
	return nil
}

func (a *app) warn(ws []string) {
	for _, w := range ws {
		fmt.Fprintf(a.errw, "warning: %s\n", w)
	}
}

func (a *app) dispatch(cmd string, args []string) error {
	if cmd == "init" {
		return a.cmdInit(args)
	}
	if err := a.load(); err != nil {
		return err
	}
	switch cmd {
	case "add":
		return a.cmdAdd(args)
	case "claim", "start":
		return a.cmdClaim(args)
	case "release":
		return a.cmdRelease(args)
	case "done", "park", "drop":
		return a.cmdStatus(cmd, args)
	case "note":
		return a.cmdNote(args)
	case "ls":
		return a.cmdLs(args)
	case "epics":
		return a.cmdEpics(args)
	case "who":
		return a.cmdWho(args)
	case "tags":
		return a.cmdTags(args)
	case "find":
		return a.cmdFind(args)
	case "show":
		return a.cmdShow(args)
	case "status":
		return a.cmdSnapshot(args)
	case "board":
		return a.cmdBoard(args)
	case "summary":
		return a.cmdSummary(args)
	case "archive":
		return a.cmdArchive(args)
	case "push":
		return a.cmdPush(args)
	case "sync":
		return a.cmdSync(args)
	case "mcp":
		return a.cmdMCP(args)
	case "import":
		return a.cmdImport(args)
	}
	return fmt.Errorf("unknown command %q; run tt help", cmd)
}

// listFlag collects a repeatable string flag.
type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

// parse lets flags and positional arguments mix in any order.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			pos = append(pos, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if j := strings.Index(name, "="); j >= 0 {
			flags = append(flags, arg)
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			return nil, fmt.Errorf("unknown flag %s", arg)
		}
		flags = append(flags, arg)
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			continue
		}
		if i+1 >= len(args) {
			return nil, fmt.Errorf("flag %s needs a value", arg)
		}
		i++
		flags = append(flags, args[i])
	}
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	return pos, nil
}

func need(pos []string, n int, what string) error {
	if len(pos) != n {
		return fmt.Errorf("usage: tt %s", what)
	}
	return nil
}

// project resolves -p, else the project of the working folder.
func (a *app) project(p string) (string, error) {
	if p != "" {
		if _, err := a.cfg.Project(p); err != nil {
			return "", err
		}
		return p, nil
	}
	proj, err := a.cfg.ProjectFor(a.cwd)
	if err != nil {
		return "", err
	}
	return proj.Key, nil
}

// projectOrAll is like project, but outside any project means all.
func (a *app) projectOrAll(p string) (string, error) {
	if p != "" {
		return a.project(p)
	}
	if proj, err := a.cfg.ProjectFor(a.cwd); err == nil {
		return proj.Key, nil
	}
	return "", nil
}

// caller is "you"; a claim made from the CLI (you-xxxxxx) counts as yours.
func (a *app) caller(id string, force bool) tracker.Caller {
	c := tracker.Caller{Name: "you", Force: force}
	if t, err := a.tr.Store.Get(id); err == nil && strings.HasPrefix(t.ClaimedBy, "you-") {
		c.ClaimID = t.ClaimedBy
	}
	return c
}

func readFile(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (a *app) cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	name := fs.String("name", "", "project key")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	st := store.Store{Root: a.root}
	if err := st.Init(); err != nil {
		return err
	}
	p, err := config.Register(a.root, a.cwd, *name)
	if err != nil {
		return err
	}
	if err := st.Locked(func() error { return st.Commit(p.Key + ": init") }); err != nil {
		return err
	}
	fmt.Fprintln(a.out, p.Key)
	return nil
}

func (a *app) cmdAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	p := fs.String("p", "", "project")
	epic := fs.Bool("epic", false, "")
	parent := fs.String("parent", "", "")
	typ := fs.String("type", "", "")
	jiraFlag := fs.Bool("jira", false, "")
	priority := fs.String("priority", "", "")
	spec := fs.String("spec", "", "")
	planFile := fs.String("plan-file", "", "")
	body := fs.String("body", "", "")
	var tags, repos listFlag
	fs.Var(&tags, "tag", "")
	fs.Var(&repos, "repo", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, `add "title" [flags]`); err != nil {
		return err
	}
	if *epic {
		if *parent != "" {
			return errors.New("--epic and --parent don't mix")
		}
		*typ = "epic"
	}
	project := *p
	if project == "" && *parent != "" {
		project, _ = store.SplitID(*parent)
	}
	project, err = a.project(project)
	if err != nil {
		return err
	}
	plan, err := readFile(*planFile)
	if err != nil {
		return err
	}
	t, warns, err := a.tr.Add(tracker.AddInput{
		Title: pos[0], Project: project, Type: *typ, Parent: *parent, Priority: *priority,
		Body: *body, Plan: plan, Spec: *spec, Jira: *jiraFlag, Tags: tags, Repos: repos,
	}, tracker.Caller{Name: "you"})
	if err != nil {
		return err
	}
	a.warn(warns)
	fmt.Fprintln(a.out, t.ID)
	return nil
}

func (a *app) cmdClaim(args []string) error {
	fs := flag.NewFlagSet("claim", flag.ContinueOnError)
	force := fs.Bool("force", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, "claim <id> [--force]"); err != nil {
		return err
	}
	id, warns, err := a.tr.Claim(pos[0], tracker.Caller{Name: "you", Force: *force})
	if err != nil {
		return err
	}
	a.warn(warns)
	fmt.Fprintln(a.out, id)
	return nil
}

func (a *app) cmdRelease(args []string) error {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	force := fs.Bool("force", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, "release <id> [--force]"); err != nil {
		return err
	}
	ws, err := a.tr.Release(pos[0], a.caller(pos[0], *force))
	a.warn(ws)
	return err
}

var statusOf = map[string]string{"done": "done", "park": "parked", "drop": "dropped"}

func (a *app) cmdStatus(cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	force := fs.Bool("force", false, "")
	summaryFile := fs.String("summary-file", "", "")
	note := fs.String("note", "", "")
	var commits listFlag
	fs.Var(&commits, "commit", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, cmd+" <id> [flags]"); err != nil {
		return err
	}
	status := statusOf[cmd]
	in := tracker.UpdateInput{ID: pos[0], Status: &status, AddCommits: commits, Note: *note}
	if *summaryFile != "" {
		s, err := readFile(*summaryFile)
		if err != nil {
			return err
		}
		in.Summary = &s
	}
	t, warns, err := a.tr.Update(in, a.caller(pos[0], *force))
	if err != nil {
		return err
	}
	a.warn(warns)
	fmt.Fprintf(a.out, "%s %s\n", t.ID, t.Status)
	return nil
}

func (a *app) cmdNote(args []string) error {
	fs := flag.NewFlagSet("note", flag.ContinueOnError)
	force := fs.Bool("force", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, `note <id> "text" [--force]`); err != nil {
		return err
	}
	_, warns, err := a.tr.Update(tracker.UpdateInput{ID: pos[0], Note: pos[1]}, a.caller(pos[0], *force))
	a.warn(warns)
	return err
}

func (a *app) lines(ts []task.Task) {
	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	for _, t := range ts {
		claimed := t.ClaimedBy
		if claimed == "" {
			claimed = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", t.ID, t.Type, t.Status, claimed, t.Title)
	}
	w.Flush()
}

func (a *app) cmdLs(args []string) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	p := fs.String("p", "", "")
	f := store.Filter{}
	fs.StringVar(&f.Status, "s", "", "")
	fs.StringVar(&f.Type, "type", "", "")
	fs.StringVar(&f.Parent, "parent", "", "")
	fs.StringVar(&f.Tag, "tag", "", "")
	fs.StringVar(&f.Since, "since", "", "")
	claimed := fs.Bool("claimed", false, "")
	jiraFlag := fs.Bool("jira", false, "")
	archived := fs.Bool("archived", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 0, "ls [flags]"); err != nil {
		return err
	}
	if f.Project, err = a.projectOrAll(*p); err != nil {
		return err
	}
	yes, no := true, false
	if *claimed {
		f.Claimed = &yes
	}
	if *jiraFlag {
		f.Jira = &yes
	}
	if !*archived {
		f.Archived = &no
	}
	ts, warns, err := a.tr.List(f)
	if err != nil {
		return err
	}
	a.warn(warns)
	a.lines(ts)
	return nil
}

// progress counts an epic's tasks (dropped excluded) from a loaded list.
func progress(all []task.Task, epicID string) (int, int) {
	done, total := 0, 0
	for _, t := range all {
		if t.Parent != epicID || t.Type != "task" || t.Status == "dropped" {
			continue
		}
		total++
		if t.Status == "done" {
			done++
		}
	}
	return done, total
}

func (a *app) cmdEpics(args []string) error {
	fs := flag.NewFlagSet("epics", flag.ContinueOnError)
	p := fs.String("p", "", "")
	archived := fs.Bool("archived", false, "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	project, err := a.projectOrAll(*p)
	if err != nil {
		return err
	}
	all, warns, err := a.tr.Store.All(project)
	if err != nil {
		return err
	}
	a.warn(warns)
	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	for _, t := range all {
		if t.Type != "epic" || (!*archived && store.IsArchived(t)) {
			continue
		}
		done, total := progress(all, t.ID)
		fmt.Fprintf(w, "%s\t%s\t%d/%d\t%s\n", t.ID, t.Status, done, total, t.Title)
	}
	return w.Flush()
}

func (a *app) cmdWho(args []string) error {
	if err := need(args, 1, "who <path|repo>"); err != nil {
		return err
	}
	ts, err := a.tr.WhoTouches(args[0])
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	for _, t := range ts {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", t.ID, t.ClaimedBy, t.ClaimedAt, t.Title, strings.Join(t.Files, ","))
	}
	return w.Flush()
}

func (a *app) cmdTags(args []string) error {
	fs := flag.NewFlagSet("tags", flag.ContinueOnError)
	p := fs.String("p", "", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	project, err := a.projectOrAll(*p)
	if err != nil {
		return err
	}
	m, err := a.tr.Tags(project)
	if err != nil {
		return err
	}
	tags := make([]string, 0, len(m))
	for t := range m {
		tags = append(tags, t)
	}
	sort.Slice(tags, func(i, j int) bool {
		if m[tags[i]] != m[tags[j]] {
			return m[tags[i]] > m[tags[j]]
		}
		return tags[i] < tags[j]
	})
	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	for _, t := range tags {
		fmt.Fprintf(w, "%s\t%d\n", t, m[t])
	}
	return w.Flush()
}

func (a *app) cmdFind(args []string) error {
	fs := flag.NewFlagSet("find", flag.ContinueOnError)
	p := fs.String("p", "", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, `find "text" [-p key]`); err != nil {
		return err
	}
	project, err := a.projectOrAll(*p)
	if err != nil {
		return err
	}
	hits, warns, err := a.tr.Find(project, pos[0])
	if err != nil {
		return err
	}
	a.warn(warns)
	ts := make([]task.Task, len(hits))
	for i, h := range hits {
		ts[i] = h.Task
	}
	a.lines(ts)
	return nil
}

func (a *app) cmdShow(args []string) error {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "")
	args, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(args, 1, "show <id> [--json]"); err != nil {
		return err
	}
	if *asJSON {
		return a.showJSON(args[0])
	}
	t, kids, err := a.tr.Get(args[0])
	if err != nil {
		return err
	}
	fmt.Fprintf(a.out, "# %s\n", t.Path)
	a.out.Write(t.Marshal())
	if t.Type == "epic" {
		done, total := progress(kids, t.ID)
		fmt.Fprintf(a.out, "\nprogress: %d/%d\n", done, total)
	}
	if len(kids) > 0 {
		fmt.Fprintln(a.out, "\nchildren:")
		a.lines(kids)
	}
	return nil
}

func (a *app) cmdSummary(args []string) error {
	if err := need(args, 1, "summary <epic>"); err != nil {
		return err
	}
	d, err := a.tr.DraftSummary(args[0])
	if err != nil {
		return err
	}
	fmt.Fprint(a.out, d)
	return nil
}

func (a *app) cmdArchive(args []string) error {
	fs := flag.NewFlagSet("archive", flag.ContinueOnError)
	p := fs.String("p", "", "")
	days := fs.Int("days", 30, "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	project, err := a.projectOrAll(*p)
	if err != nil {
		return err
	}
	n, err := a.tr.ArchiveStale(project, time.Duration(*days)*24*time.Hour)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.out, "archived %d\n", n)
	return nil
}

func (a *app) cmdPush(args []string) error {
	if err := need(args, 1, "push <id>"); err != nil {
		return err
	}
	warns, err := a.tr.Push(args[0])
	a.warn(warns)
	return err
}

func (a *app) cmdSync(args []string) error {
	if err := need(args, 0, "sync"); err != nil {
		return err
	}
	warns, err := a.tr.Sync()
	a.warn(warns)
	return err
}

func (a *app) cmdMCP(args []string) error {
	if err := need(args, 0, "mcp"); err != nil {
		return err
	}
	if err := a.tr.Store.Init(); err != nil {
		return err
	}
	return mcpserver.New(a.tr, a.cwd).Run(context.Background(), &mcp.StdioTransport{})
}

func (a *app) cmdImport(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	historyFile := fs.String("history", "", "")
	memoryFile := fs.String("memory", "", "")
	p := fs.String("p", "", "")
	notes := fs.String("notes", "", "folder holding the notes (default: the history file's folder)")
	dryRun := fs.Bool("dry-run", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 || (*historyFile == "" && *memoryFile == "") {
		return errors.New("usage: tt import --history f --memory f -p key [--notes dir] [--dry-run]")
	}
	project, err := a.project(*p)
	if err != nil {
		return err
	}
	var entries []importer.Entry
	for _, src := range []struct {
		file  string
		parse func(io.Reader) []importer.Entry
	}{{*historyFile, importer.ParseHistory}, {*memoryFile, importer.ParseMemory}} {
		if src.file == "" {
			continue
		}
		f, err := os.Open(src.file)
		if err != nil {
			return err
		}
		entries = append(entries, src.parse(f)...)
		f.Close()
		if *notes == "" {
			abs, err := filepath.Abs(src.file)
			if err != nil {
				return err
			}
			*notes = filepath.Dir(abs)
		}
	}
	if !*dryRun {
		if err := a.tr.Store.Init(); err != nil {
			return err
		}
	}
	n, err := importer.Import(a.tr, project, *notes, entries, *dryRun, a.out)
	if err != nil {
		return err
	}
	if *dryRun {
		fmt.Fprintf(a.out, "%d to import (dry run, nothing written)\n", n)
	} else {
		fmt.Fprintf(a.out, "imported %d\n", n)
	}
	return nil
}
