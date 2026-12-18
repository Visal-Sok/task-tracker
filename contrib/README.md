# Progress views

Two read-only ways to watch tt, both fed by `tt status --json`.

## tmux popup: `tmux/tt-progress`

Needs `fzf` and `jq`; `bat` for coloured previews if present.

```sh
ln -s "$PWD/contrib/tmux/tt-progress" ~/.local/bin/tt-progress
```

```tmux
# prefix then T
bind T display-popup -d "#{pane_current_path}" -w 90% -h 80% -b rounded \
  -S "fg=#7aa2f7" -T "#[fg=#bb9af7,bold] 󰄬 tt " -E "$HOME/.local/bin/tt-progress"
```

Shows the pane's tt project (every project when the folder isn't one): who is working on
what, open epics with progress bars, and the last 10 finished items. Enter on an epic
lists its tasks; Enter on a task opens it in a pager; Esc goes back; ctrl-a toggles this
project / all projects; ctrl-r reloads.

## GNOME Shell extension: `gnome/tt-progress`

GNOME Shell 50. A check-box icon in the top bar with the number of tasks in progress; the
menu lists WORKING NOW (agent, how long, which feature), FEATURES (progress bars) and
RECENTLY FINISHED. Clicking a row opens its markdown file. A toast appears when an item
finishes or an agent takes over another's claim.

It watches the data repo's `.git` (`$TT_HOME`, default `~/.task-tracker`) and runs
`tt status --json --all` after each commit, plus once a minute.

```sh
contrib/gnome/tt-progress/install.sh   # symlinks into ~/.local/share/gnome-shell/extensions
# log out and in once, then:
gnome-extensions enable tt-progress@visal-sok.github.io
```

Tests for the pure parts: `gjs -m contrib/gnome/tt-progress/tests/run.js`.
