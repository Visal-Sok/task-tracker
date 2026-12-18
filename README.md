# tt

A small task tracker for one developer and the coding agents working alongside them.

Features (epics), tasks and subtasks are plain markdown files in one git repo
(`~/.task-tracker`). You use them through the `tt` command, and agents such as Claude Code,
Codex and agy use them through an MCP server built into the same binary. Agents claim work
before they touch code, so two agents never overwrite each other. You can also push items
to Jira (one way) and watch progress from a tmux popup or the GNOME top bar.

```
$ tt status
DOING (3)
  wms-3    claude-code-1a2b3c  wms-1  Top-up job scheduler
  wms-6    codex-92d65d        wms-5  Revenue tiles
  wms-8    you-11ee1d                 Fix stock rounding on partial cycle counts

EPICS (2)
  wms-1    todo                1/3    Pick zone top-ups
  wms-5    todo                0/1    Portal dashboard
```

**Install:** see [docs/INSTALL.md](docs/INSTALL.md). The short version, on Linux, macOS or
WSL with Go 1.27+ and git:

```sh
go install github.com/Visal-Sok/task-tracker/cmd/tt@latest
cd ~/code/myproject && tt init          # register this folder as a project
claude mcp add --scope user tt -- tt mcp   # let Claude Code use it
```

## Why

Notes about what is done, what is in progress and what comes next tend to end up scattered
across memory files and spec checklists, where they go stale and are hard to search. "Was
this done before?" should take one query. When several agents work at once, each also needs
to know what the others are touching, and why there are uncommitted changes it didn't make.

## How it works

**The files are the database.** Each item is one markdown file. Its front matter holds the
fields, one per line, so `grep -l '^status: doing' ~/.task-tracker/*/tasks/*` works. Below
the front matter come a free-text description and `## Plan`, `## Summary` and `## Log`
sections:

```markdown
---
id: wms-3
title: Top-up job scheduler
project: wms
type: task
parent: wms-1
status: doing
claimed_by: claude-code-1a2b3c
claimed_at: 2026-12-18T10:41:00+07:00
tags: [feature, stock]
files: [wms-warehouses/app/Jobs/TopUpJob.php]
commits: [wms-warehouses@9f3c2a1b7d004e5f]
...
---

Moves stock from reserve to the pick face when a face runs low.

## Plan
- Queue a `TopUpJob` when stock drops under the threshold

## Log
- 2026-12-18 created (you)
- 2026-12-18 claimed (claude-code-1a2b3c)
```

**Every change is a git commit** in `~/.task-tracker`, so you get full history and undo for
free. tt never reads from or writes to the repos it tracks.

**Projects follow folders.** `tt init` in `~/wms` registers the `wms` project, and any
folder below it belongs to that project. Commands and agents pick the project from the
current folder; `-p key` overrides it.

**Claims.** `claim` gives the caller a claim id such as `claude-code-a1b2c3`. While the
claim is held, only its holder can change the item; anyone else needs `--force`. A claim
never expires: release it, finish the item, or take it over with `--force`. Agents record
the files they change on the item. When an agent finds uncommitted changes it didn't make,
`who` / `who_touches` names the claim they belong to.

**Epics first.** New feature work goes under an epic (a feature). The server's instructions
tell agents to find a matching epic, or create one, before adding a task. Generic work such
as bug fixes and small improvements can stand alone.

**Jira is optional and one way.** Items marked for Jira are created and kept up to date in
the project's Jira project. Nothing flows back from Jira.

## Commands

```
tt init [--name key]                  register this folder as a project
tt add "title" [--epic | --parent id] [--tag x]... [--jira] ...
tt claim <id>     tt release <id>     tt done <id> [--commit repo@sha]...
tt park <id>      tt drop <id>        tt note <id> "text"
tt ls [-s status] [--type] [--tag] ...  tt epics    tt board    tt tags
tt find "text"                        search titles, tags and bodies, archive included
tt show <id> [--json]                 an item and its children
tt status [--all] [--json]            work in flight and open epics
tt who <path|repo>                    which claim touches this path
tt summary <epic>                     draft an epic summary from its tasks
tt archive [--days 30]                move old finished items to archive/<month>/
tt push <id>      tt sync             push to Jira / retry failed pushes
tt mcp                                run the MCP server on stdio
```

Run `tt help` for every flag.

## For agents (MCP)

`tt mcp` exposes 12 tools: `list_projects`, `list_tasks`, `search_tasks`, `get_task`,
`create_task`, `claim_task`, `update_task`, `release_task`, `draft_summary`,
`push_to_jira`, `who_touches` and `list_tags`. The server also sends the agent its
workflow: search before starting, put features under an epic, claim before changing code,
record files, finish with status `done` plus the commits, and leave other claims' changes
alone. Claims are named after the client (`claude-code-…`, `codex-…`), so you can see which
agent is on what.

## Progress views

Both views only read. They run `tt status --json` and `tt show <id> --json`, and refresh
when the data repo gets a new commit.

- **tmux popup** (`prefix` + `T`): what's in progress, epics with progress bars, recent
  finishes, and a readable card for the highlighted item.
- **GNOME Shell extension**: a top-bar icon with the number of tasks in progress. The menu
  unfolds features into their tasks and shows a card for any task. It also pops a
  notification when an item finishes or an agent takes over a claim.

Setup is in [docs/INSTALL.md](docs/INSTALL.md#5-progress-views-optional); details are in
[contrib/README.md](contrib/README.md).

## Platform support

| Platform | Status |
|---|---|
| Linux | Supported. Everything here was built and tested on Ubuntu with GNOME 50. |
| WSL 2 | Works like Linux. All agents must run inside WSL and share its `~/.task-tracker`. |
| macOS | Should work (the same Unix calls); not tested. No GNOME view; the tmux popup works. |
| Windows (native) | Not yet: the write lock uses `flock`, so it does not compile for Windows. Use WSL. |

## Development

```sh
go test -race ./...                          # Go
gjs -m contrib/gnome/tt-progress/tests/run.js  # GNOME extension's pure parts
shellcheck contrib/tmux/tt-progress
```

Try changes against a throwaway data folder, not your real one:
`TT_HOME=$(mktemp -d) tt init`.

The design and its reasoning are in [docs/design.md](docs/design.md).
