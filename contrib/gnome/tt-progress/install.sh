#!/usr/bin/env bash
# Links the tt progress GNOME Shell extension into the user's extensions
# folder (a symlink, so `git pull` updates it). It does not enable it.
set -euo pipefail
UUID="tt-progress@visal-sok.github.io"
SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEST="${XDG_DATA_HOME:-$HOME/.local/share}/gnome-shell/extensions/$UUID"
mkdir -p "$(dirname "$DEST")"
if [ -e "$DEST" ] && [ ! -L "$DEST" ]; then
    echo "install.sh: $DEST exists and is not a link; move it away first" >&2
    exit 1
fi
ln -sfn "$SRC" "$DEST"
echo "Linked $DEST -> $SRC"
echo
echo "Wayland cannot restart GNOME Shell in place, so the first time:"
echo "  1. log out and back in;"
echo "  2. gnome-extensions enable $UUID"
echo "Later changes need another log out and in."
