# treesitter_nix — CGO bindings for tree-sitter-nix

This directory contains the CGO glue (`binding.go`) that exposes the
tree-sitter-nix parser to Go.

## How it works

The C source files (`parser.c`, `scanner.c`, `tree_sitter/parser.h`) are
**not checked in**. Instead:

- `upstream` is a symlink to the `src/` directory of the
  [tree-sitter-nix](https://github.com/nix-community/tree-sitter-nix) source.
  It is gitignored and set automatically by the flake.
- `parser.c`, `scanner.c`, and `tree_sitter` are stable symlinks pointing
  into `./upstream/`. These *are* checked in.

## Setup

The `upstream` symlink is created automatically when you:

- **Enter the devShell:** `nix develop`
- **Build with nix:** `nix build .#tsgo`

To set it up manually:

```sh
ln -sfn /path/to/tree-sitter-nix/src internal/nixparser/treesitter_nix/upstream
```
