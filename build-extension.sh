#!/usr/bin/env bash
set -euo pipefail

OUTPATH="${1:?Usage: build-extension.sh <output-path>}"

cd "$(dirname "$0")"

echo "==> Building tsgo..."
nix-shell -p go --run "go build -o tsgo ./cmd/tsgo/"

echo "==> Building extension..."
cd _extension
npm run bundle --silent
mkdir -p lib
cp ../tsgo lib/tsgo

echo "==> Packaging VSIX..."
npx @vscode/vsce package --no-dependencies --allow-missing-repository --allow-unused-files-pattern -o "$OUTPATH" 2>&1

echo "==> Done: $OUTPATH"
