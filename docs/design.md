# tt: personal task tracker, design

Date: 2026-12-18. Status: approved 2026-12-18 (revised the same day: epics, subtasks, claims, per-project storage, tags, epic plan/summary archive).

## Intent

A small Jira-like tracker for one developer (the WMS lead). It records what was done, what is in progress and what is next, across several projects (WMS, OCPP, ...). Every coding agent (Claude Code, agy in t3code, others) reads and updates it through one MCP server, with no per-agent setup beyond registering that server. Items worth showing as visible work are pushed to Jira; small ones stay local as an archive. Finished features keep a plan and a summary, mainly for the lead to read later.

Why: work status currently lives in memory notes (`.memory/MEMORY.md` "Current state", `.memory/HISTORY.md`, spec checklists) where it goes stale and can't be queried. "Was this done before?" should be one query. Several agents work at once, so work must be claimed to avoid overwrites and to explain uncommitted changes another agent finds.

## Goals

- One record of epics (features), tasks and subtasks per project, readable by people, agents and grep.
- Agents list, search, create, claim and close items over MCP; claims stop agents overwriting each other.
- Items flagged for Jira are created and kept up to date in that project's Jira project (one-way).
- Each finished epic carries a summary (and optionally a plan) and is archived by month for reading.
- Fast enough that agents query it freely at the start of a task.

## Non-goals (for now)

- Two-way Jira sync (Jira edits never flow back).
- A web UI or kanban in the browser. `tt board` prints to the terminal.
- Multiple users, permissions, sharing with a team.
- A database or index. See "Search".
- Reading anything from the tracked repos, including their git state or commit messages.

## Anti-goals

- **The tool writes into or depends on the repos it tracks.** All data lives under `~/.task-tracker`.
- Anything that makes the files unreadable or uneditable without `tt`. If the tool falls short, a person or agent must be able to grep and edit the files on the spot.
- Status drifting back into memory notes.

## Approaches considered

1. **Adopt Backlog.md** (markdown tasks + CLI + MCP). Rejected: no Jira push, no project-to-Jira mapping, stores its backlog inside the repo.
2. **Go server, SQLite as the record.** Rejected: data hidden behind the tool; if a query the tool lacks is needed, nothing can be done on the spot.
3. **Go server, markdown files as the record, queried by scanning the files.** **Chosen.** Files stay greppable and hand-editable; the server parses them on each query. If plain scanning proves too weak, an index can be added later (seed task below).

## Data layout

```
~/.task-tracker/                 one git repo, tracker history only
  .lock                          write lock (git-ignored)
  wms/
    project.yaml
    tasks/wms-42-pick-zone-top-ups.md      open and in-progress items
    archive/2026-12/wms-40-....md          finished epics with their tasks and subtasks
  ocpp/
    project.yaml
    tasks/...
  tt/
    project.yaml
    tasks/tt-1-search-needs-more-than-grep.md
```

`<project>/project.yaml`:

```yaml
name: WMS
paths: [~/wms]                 # any folder under these paths belongs to this project
jira:                          # optional; without it nothing is pushed
  project: WMS                 # Jira project key (placeholder)
  issue_types: { epic: Epic, task: Task, subtask: Subtask }   # as the Jira project spells them
  status_map: { todo: "To Do", doing: "In Progress", done: "Done" }
tags: [billing, cfs, picking, stock, cycle-count, portal]     # project areas, added to the shared list
```

### Which project a folder belongs to

- `tt init` run in a folder registers it: the project key and folder name default to the folder's base name (`~/wms` → `wms`), with `--name` to choose another. If the key already exists for a different path, `init` refuses and asks for `--name`.
- Any folder at or below a registered path belongs to that project; nested registrations take the longest match. An agent in `~/wms/gateway` is in `wms`, not a new `gateway` project.
- A folder under no registered path: commands that need a project fail with `no project for <dir>; run tt init or pass -p`.

### Item file

Front matter is flat, one field per line, so `grep -l '^status: doing' ~/.task-tracker/wms/tasks/*` works.

```markdown
---
id: wms-42
title: Pick zone + top-ups
project: wms
type: task               # epic | task | subtask
parent: wms-40           # epic id for a task, task id for a subtask; empty for epics
status: doing            # todo | doing | done | parked | dropped
claimed_by: claude-7f3a9c   # claim id of the agent working on it; empty when free
claimed_at: 2026-12-12T09:14:00+07:00
priority: normal         # low | normal | high
jira: true               # push to Jira
jira_key: WMS-118        # set by tt after the first push
jira_pending: false      # true when the last push failed
repos: [wms-warehouses, wms-transfers, wms-frontend]
files: [wms-warehouses/app/Jobs/TopUpPickZone.php]   # paths the claim changed, relative to the project path
spec: pick-zone-replenishment-spec.md
tags: [feature, stock, picking]
commits: []              # "repo@sha", entered by the agent or you; never read from git
created: 2026-12-10
started: 2026-12-12
finished:
---

Free notes: scope, decisions, links.

## Log
- 2026-12-12 claimed (claude-7f3a9c)
- 2026-12-15 top-up job done, UI left (claude-7f3a9c)
```

- IDs are `<project>-<n>`, one sequence per project for all types. The filename is the id plus a slug of the title; the `id` field is authoritative, so files can move between `tasks/` and `archive/`.
- `parked` and `dropped` match the `.archive/parked` and `.archive/scrapped` meanings.

## Epics, tasks and subtasks

- **Epic = a feature** ("Pick zone + top-ups", "Table Query V2"): the goal, the spec link, its tasks.
- **Task** = a piece of work under an epic (or standalone). **Subtask** = a step of a task. Depth stops there: an epic has no parent, a task's parent is an epic or empty, a subtask's parent is a task.
- An epic's status is set by hand, never derived. Lists and the board show progress as `done/total` over its tasks (dropped ones excluded), so "which features are in flight and how far along" is one query.

### Epic plan and summary

- An epic body may have a `## Plan` section, written when it starts. For a big feature it can just link the spec.
- Closing an epic (`done`) requires a `## Summary`: what shipped, decisions, what differed from the plan, follow-ups, commits. `done` without one is refused with `epic needs a summary`.
- `tt summary <epic>` (and MCP `draft_summary`) returns a draft built from the epic's tasks: titles, statuses, log lines and commits. The agent or the lead edits it into prose and passes it with `done`.
- On `done`, the epic and all its tasks and subtasks move to `<project>/archive/<YYYY-MM of finished>/`. Tasks left open under it are refused first (`open tasks: wms-43, wms-44`) unless parked or dropped. A `parked` or `dropped` epic needs no summary and moves the same way.
- A task done without an epic stays in `tasks/` (no summary needed); `tt archive` moves standalone done tasks older than 30 days to the archive month folder.

## Tags

Free-form labels, inspired by commit types but independent of git. Two kinds, both optional and mixable:

- **Kind** (shared by all projects): `feature`, `bug`, `hotfix`, `perf`, `refactor`, `chore`, `docs`, `test`, `security`, `infra`, `deps`, `data` (migrations, backfills, imports), `spike` (research, prototype), `debt` (known shortcut to repay), `cleanup`.
- **Area** (shared): `ui`, `ux`, `a11y`, `api`, `mobile`, `reports`, `integrations`; plus each project's own `tags` from `project.yaml`.

Tags are lowercase `[a-z0-9-]`. Unknown tags are accepted with a warning naming the closest known one, so typos surface. `tt tags [-p]` lists tags in use with counts. MCP tool descriptions carry the list so agents pick from it.

## Claims

Purpose: one agent works on an item at a time, nothing it writes gets overwritten, and an agent that finds uncommitted changes in a code repo can see whose they are.

- **Claiming.** `claim_task` on a free task or subtask sets `claimed_by` to a new claim id (`<client name>-<6 random hex>`, e.g. `claude-7f3a9c`), `claimed_at`, and status `doing`, and returns the id. Epics are not claimed; work happens in their tasks.
- **The claim id is the agent's identity for that item.** Every write to a claimed item must carry it; anyone else is refused with `claimed by <id> since <time>`. Reads are always open. This holds whether agents run their own MCP server or share one, and lets an agent hand a subtask to a subagent by passing the id on.
- **Independent claims.** A task and its subtasks are claimed separately, so two agents can work subtasks of one task in parallel.
- **Release.** `done`, `parked` or `dropped` releases the claim; `release_task` releases and sets `todo`.
- **No expiry.** Claims never time out. Stale claims are visible through `claimed_at`; the lead clears one with `tt release <id> --force`. An agent takes over a claim (`force: true`) only when the lead explicitly told it to; the takeover is logged.
- **Files.** While working, the agent records the paths it changes (`add_files`). `who_touches` answers "which claim changed this file / this repo" from the `files` and `repos` of claimed items, so an agent seeing a dirty repo leaves another claim's changes alone (no revert, no commit of them) and commits its own by path. This relies on agents recording files; nothing inspects the repos.
- **CLI.** The lead acts as `you`; changing an item someone else has claimed needs `--force`.
- **Concurrency.** Every write (read, check claim, write file, git commit) runs under an exclusive lock on `~/.task-tracker/.lock`, so two simultaneous claims can't both win and commits never race.

## Behaviour

### CLI (`tt`)

- `tt init [--name key]`: register the current folder as a project.
- `tt add "title" [-p] [--epic | --parent <id>] [--jira] [--tag x]...`
- `tt claim <id>`, `tt release <id> [--force]`, `tt done <id> [--commit repo@sha]... [--summary-file f]`, `tt park <id>`, `tt drop <id>`, `tt note <id> "text"`
- `tt ls [-p] [-s] [--type] [--parent] [--tag] [--claimed] [--jira] [--since] [--archived]`, `tt epics [-p]`, `tt who <path|repo>`, `tt tags [-p]`
- `tt find "text"` (searches `tasks/` and `archive/`), `tt show <id>`, `tt board [-p]`, `tt summary <epic>`, `tt archive`
- `tt push <id>`, `tt sync`, `tt mcp`

### MCP tools

`list_projects`, `list_tasks`, `get_task` (with children), `search_tasks`, `create_task`, `claim_task`, `release_task`, `update_task` (claim id required on a claimed item; status, fields, note, tags, commits, files, plan, summary), `draft_summary`, `who_touches`, `list_tags`, `push_to_jira`. Each write appends a log line naming the claim id, or the client name for unclaimed writes. Project defaults to the one matching the server's working folder; tools accept `project` explicitly.

### Search

Every query reads and parses the project's files (expected: a few thousand small files, well under a second), archive included. Filters match front matter fields. Text search is case-insensitive substring over title, tags and body, title hits ranked above body hits. No stemming or fuzzy matching yet.

### Jira push (one-way)

- Target is Jira Cloud (`*.atlassian.net`, REST API v3, basic auth with email + API token).
- Applies only to items with `jira: true` in a project with a `jira` block.
- On create or change of a flagged item: create the issue if there is no `jira_key`, otherwise update summary and description, and move status using `status_map` (by transition name).
- Issue type from `issue_types[type]`; children link to the parent's `jira_key` through `fields.parent`. A subtask whose parent isn't in Jira yet stays pending with a warning; a task whose epic isn't in Jira is pushed without a parent link, with a warning. Claim fields, `files` and the log are never sent; an epic's description is its plan, then its summary once done.
- Failures don't block the local change: the item gets `jira_pending: true` and `tt sync` retries.
- Credentials from environment (`JIRA_BASE_URL`, `JIRA_EMAIL`, `JIRA_API_TOKEN`) or `~/.config/tt/credentials`, never under `~/.task-tracker`.

### Git

`~/.task-tracker` is one git repo. Every write by `tt` commits there with a message like `wms-42: done`; hand edits ride along in the next commit. `tt` never runs git anywhere else.

## Rollout

1. Build `tt` in `~/tools/tt` (Go 1.27, single binary, tests first).
2. `tt init` in `~/wms` and `~/tools/tt` (and the OCPP folder); fill in Jira blocks.
3. Register `tt mcp` for Claude Code (user scope) and for agy (`~/.gemini/config/mcp_config.json`).
4. Import: entries in `~/wms/.memory/HISTORY.md` become `done` epics in `wms` (archived by import month, linking their memory note in place of a summary); "In flight" and "Built, awaiting prod" lines in `MEMORY.md` become `doing` epics, unclaimed.
5. `~/wms/AGENTS.md` gets a short "Work tracking" section (search before starting; claim before changing code and keep the claim id; record changed files; close with commits; epics close with a summary; uncommitted changes you didn't make belong to someone's claim, so check `who_touches` and leave them alone). Memory keeps rules and traps only; `HISTORY.md` is retired. These edits are made by hand during rollout, with the lead's OK, never by `tt`.
6. Seed task `tt-1` (todo, tags `perf`, `spike`): "Search needs more than grep: ranked/fuzzy search or an index, without giving up plain files."

## Calls made by the designer

- Name `tt`, code in `~/tools/tt`, data in `~/.task-tracker`.
- Statuses todo / doing / done / parked / dropped; priority low / normal / high.
- Auto-commit of the data repo on every `tt` write.
- Auto-push to Jira on change, with `tt sync` for retries.
- Project picked from registered paths; key defaults to the folder's base name.
- Three levels only; epic status set by hand, progress shown.
- Claim id per claim, required on writes; no expiry; takeover only on the lead's explicit say-so; CLI acts as `you` and needs `--force` on others' claims.
- Plan optional, summary required to close an epic; finished epics move to `archive/YYYY-MM/` with their children.
- Imported history becomes epics, not tasks.

## Left to the builder

Go libraries (MCP SDK, YAML, plain HTTP for Jira), slug rules, `tt board` layout, exact MCP schemas, closest-tag matching method, how the import maps `HISTORY.md` sections to tags.
