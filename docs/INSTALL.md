# Installing tt

The whole setup takes about ten minutes. Steps 1 to 3 are needed; Jira and the progress
views are optional.

1. [Install the binary](#1-install-the-binary)
2. [Register your projects](#2-register-your-projects)
3. [Connect your agents](#3-connect-your-agents)
4. [Jira (optional)](#4-jira-optional)
5. [Progress views (optional)](#5-progress-views-optional)
6. [Windows: use WSL](#6-windows-use-wsl)

## What you need

- **Linux, macOS or WSL 2.** Native Windows is not supported yet (see step 6).
- **git**, with `user.name` and `user.email` set, because tt commits every change to its data
  folder.
- **Go 1.27 or newer**, to build the binary.

## 1. Install the binary

```sh
go install github.com/Visal-Sok/task-tracker/cmd/tt@latest
```

This puts `tt` in `$(go env GOPATH)/bin`, usually `~/go/bin`. If that folder isn't on your
`PATH`, add it, or build into a folder that is:

```sh
git clone https://github.com/Visal-Sok/task-tracker.git ~/tools/tt
cd ~/tools/tt
GOBIN="$HOME/.local/bin" go install ./cmd/tt
```

Check it:

```sh
tt help
```

Cloning is worth it if you want the progress views (step 5); they live in `contrib/`.

## 2. Register your projects

Run `tt init` once in each project's top folder:

```sh
cd ~/code/wms && tt init           # project key "wms", from the folder name
cd ~/code/ocpp && tt init --name ocpp
```

The first `init` creates the data folder `~/.task-tracker` and makes it a git repo. Each
project gets `~/.task-tracker/<key>/project.yaml`:

```yaml
name: wms
paths:                     # any folder at or below these paths is in this project
    - /home/you/code/wms
tags: [billing, picking]   # optional, added by hand: this project's own tags
```

You can edit this file by hand. Add more paths to `paths` if one project spans several
folders.

Try it:

```sh
tt add "Pick zone top-ups" --epic
tt add "Top-up job scheduler" --parent wms-1 --tag feature
tt claim wms-2
tt status
```

**Data folder somewhere else?** Set `TT_HOME` (for example `export TT_HOME=~/Dropbox/tt`) in
your shell profile *and* in every agent's MCP config, so everyone sees the same files.

**Backing it up.** The data folder is an ordinary git repo with no remote. To keep it
backed up or sync it between machines, add a private remote and push it now and then:

```sh
git -C ~/.task-tracker remote add origin git@github.com:you/tt-data.git
git -C ~/.task-tracker push -u origin HEAD
```

## 3. Connect your agents

Every agent runs the same command, `tt mcp`, over stdio. Register it once per agent, at
user level, so it works in every project.

**Claude Code**

```sh
claude mcp add --scope user tt -- tt mcp
claude mcp get tt          # should say: Status: ✔ Connected
```

**Codex**

```sh
codex mcp add tt -- tt mcp
```

**Anything else** that takes a JSON MCP config (Claude Desktop, Cursor, agy, and others):

```json
{
  "mcpServers": {
    "tt": { "command": "tt", "args": ["mcp"] }
  }
}
```

If the agent can't find `tt`, give the full path from `command -v tt` in place of `"tt"`.
With a custom data folder, add `"env": { "TT_HOME": "/path/to/data" }`.

You don't need to add instructions to each agent's prompt. When an agent connects, the server
sends it the workflow: search before starting, put feature work under an epic, claim before
changing code, record the files it changes, and finish with the commits. To check, ask
an agent "what tt tasks are in progress?" in a registered project folder.

## 4. Jira (optional)

tt can create Jira issues from items and keep them up to date. Nothing comes back from Jira.

**Credentials.** Set these three as environment variables, or put them in
`~/.config/tt/credentials`, one `KEY=value` per line (environment variables win):

```sh
JIRA_BASE_URL=https://yourcompany.atlassian.net
JIRA_EMAIL=you@yourcompany.com
JIRA_API_TOKEN=...      # https://id.atlassian.com/manage-profile/security/api-tokens
```

```sh
mkdir -p ~/.config/tt && chmod 700 ~/.config/tt
$EDITOR ~/.config/tt/credentials && chmod 600 ~/.config/tt/credentials
```

Never commit this file. It lives outside the data folder on purpose.

**Per project.** Add a `jira` block to the project's `project.yaml`, spelling the issue type
and status names the way your Jira project does:

```yaml
jira:
  project: ECS
  issue_types: { epic: Epic, task: Task, subtask: Subtask }
  status_map: { todo: "To Do", doing: "In Progress", done: "Done" }
```

**Using it.** Mark an item with `tt add ... --jira` (or `jira: true` on the item); from then
on, tt pushes it when it changes. `tt push <id>` pushes one now. If a push fails, the item
is marked `jira_pending: true`, and `tt sync` retries every pending push.

## 5. Progress views (optional)

Both views need the cloned repo from step 1. They only read, and they refresh by themselves
when anything changes.

### tmux popup (prefix + T)

Needs `fzf` and `jq` (`sudo apt install fzf jq`, `brew install fzf jq`).

```sh
ln -s ~/tools/tt/contrib/tmux/tt-progress ~/.local/bin/tt-progress
```

Add to `~/.tmux.conf`:

```tmux
bind T display-popup -d "#{pane_current_path}" -w 90% -h 80% -b rounded \
  -S "fg=#7aa2f7" -T "#[fg=#bb9af7,bold] 󰄬 tt " -E "$HOME/.local/bin/tt-progress"
```

Reload with `tmux source ~/.tmux.conf`, then press prefix + T. Enter opens a feature's tasks
or a task's card, Esc goes back, ctrl-a switches between this project and all projects. The
icon in the title needs a Nerd Font; drop it if you don't have one.

### GNOME Shell extension (GNOME 50)

```sh
~/tools/tt/contrib/gnome/tt-progress/install.sh
```

Then log out and back in once (Wayland can't reload the Shell in place), and:

```sh
gnome-extensions enable tt-progress@visal-sok.github.io
```

A check-box icon appears in the top bar with the number of tasks in progress. The
extension is a symlink to the repo, so after a `git pull` you only need to log out and in
again.

## 6. Windows: use WSL

tt does not build for native Windows yet (its write lock uses a Unix-only call). Under WSL 2
it works exactly as on Linux:

1. Install a distro (`wsl --install -d Ubuntu`), then follow steps 1 to 4 **inside WSL**.
2. Keep your code inside WSL too (`~/code/...`, not `/mnt/c/...`). Project matching goes by
   path, and git is much faster there.
3. Run your agents inside WSL as well, so they all share the one `~/.task-tracker`. An agent
   that runs on the Windows side can still reach it by launching it through WSL:

   ```json
   { "mcpServers": { "tt": { "command": "wsl", "args": ["tt", "mcp"] } } }
   ```

   If `wsl` can't find `tt`, use the full path, for example
   `"args": ["/home/you/go/bin/tt", "mcp"]`.

The tmux popup works in WSL. The GNOME extension doesn't apply.

## Updating

```sh
go install github.com/Visal-Sok/task-tracker/cmd/tt@latest
# or, from a clone:
git -C ~/tools/tt pull && (cd ~/tools/tt && GOBIN="$HOME/.local/bin" go install ./cmd/tt)
```

Agents start a new `tt mcp` per session, so they pick up the new binary in their next
session.

## Uninstalling

```sh
claude mcp remove tt -s user                      # and the same in other agents
gnome-extensions uninstall tt-progress@visal-sok.github.io
rm ~/.local/bin/tt-progress "$(command -v tt)"
```

Your data stays in `~/.task-tracker` until you delete it yourself.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `no project for <dir>; run tt init or pass -p` | The folder is under no registered path. Run `tt init` in the project's top folder, or pass `-p key`. |
| An agent doesn't list the tt tools | Run `claude mcp get tt` (or the agent's equivalent). If `tt` isn't found, use the full path in the config. |
| An agent sees different tasks from you | It has a different `TT_HOME`, or it runs outside WSL. Every client must point at the same data folder. |
| `claimed by …` when updating an item | Someone else holds the claim. Release it, or pass `--force` if you really mean to take over. |
| `jira credentials missing` | Set `JIRA_BASE_URL`, `JIRA_EMAIL` and `JIRA_API_TOKEN` (step 4). |
| `git` errors such as "Please tell me who you are" | Set `git config --global user.name` and `user.email`. |
| The GNOME icon doesn't appear | Log out and in after installing, then check `gnome-extensions info tt-progress@visal-sok.github.io`. |
