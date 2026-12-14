#!/usr/bin/env bash
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
"$REPO_DIR/scripts/build.sh"

TARGET="$HOME/.gemini/config/plugins/agy-mission-control-v2"
mkdir -p "$(dirname "$TARGET")"
ln -sfn "$REPO_DIR" "$TARGET"
echo "Installed agy-mission-control-v2 -> $TARGET"
