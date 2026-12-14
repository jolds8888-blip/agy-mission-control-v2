#!/usr/bin/env bash
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

echo "[1/2] Building MCP App v2 embedded HTML..."
cd "$REPO_DIR/ui"
if [ ! -d node_modules ]; then
  npm install --no-audit --no-fund
fi
npm run build

echo "[2/2] Compiling static Go binary..."
cd "$REPO_DIR"
mkdir -p bin
GOTOOLCHAIN=local go build -trimpath -ldflags="-s -w" -o bin/agy-mc ./cmd/agy-mc
echo "Built $REPO_DIR/bin/agy-mc ($(du -h bin/agy-mc | cut -f1))"
