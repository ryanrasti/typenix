#!/usr/bin/env bash
set -euo pipefail

cd $(dirname "$(realpath "$0")")

echo "=== Generating nixlibs (builtins.d.ts, by-name.d.ts, nixpkgs.d.ts) ==="
cd internal/bundled && go run generate.go && cd ../..

echo "=== Building typenix ==="
go build -tags noassert -ldflags="-s -w" -o _extension/lib/typenix ./cmd/tsgo

echo "=== Copying nixlibs next to binary (for go-to-definition) ==="
mkdir -p _extension/lib/nixlibs
cp internal/bundled/nixlibs/*.d.ts _extension/lib/nixlibs/

echo "=== Building extension ==="
cd _extension
npm run build

echo "=== Packaging VSIX ==="
npx @vscode/vsce package --no-dependencies --allow-package-secrets slack -o "typenix.vsix"

echo "=== Installing extension ==="
code --install-extension "typenix.vsix" --force

echo "=== Done! Restart VS Code to pick up changes ==="
