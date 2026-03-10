# typenix starter

Type-checked Nix with IDE support — hover, go-to-definition, and real type errors.

## Quick start

```bash
nix develop
typenix          # type-check all .nix files in this directory
```

You should see:

```
check.nix:23:43 - error TS2322: Type 'number' is not assignable to type 'string'.
```

## What's in here

- **`check.nix`** — a nix package file with typed `lib` and `stdenv` params, a deliberate type error (`lib.concatStringsSep` called on a list of numbers, not strings), and examples of hover/go-to-definition targets
- **`tsconfig.json`** — minimal config; typenix automatically includes builtins and nixpkgs types
- **`flake.nix`** — dev shell that puts `typenix` on your PATH

## IDE support

Install the typenix VS Code extension, then open this folder. You get:

- **Hover** over `version`, `isLinux`, `greeting` to see inferred types
- **Go-to-definition** on `lib.concatStringsSep` or `stdenv.mkDerivation` jumps to the type declaration
- **Autocomplete** after `lib.` or `stdenv.` shows all available functions
- **Type errors** show inline as you type

## Type annotations

Use `# @ts:` comments to annotate nix function parameters with types:

```nix
# @ts: { lib: Lib; stdenv: Stdenv; [key: string]: any }
{ lib, stdenv }:
```

The `Lib`, `Stdenv`, `Platform`, and `Derivation` types are bundled — no imports needed.

## Adding to your own project

Copy the `flake.nix` input and dev shell pattern, add a `tsconfig.json`:

```json
{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ES2022",
    "moduleResolution": "bundler",
    "strict": true,
    "noEmit": true,
    "allowArbitraryExtensions": true,
    "typeRoots": []
  },
  "include": ["**/*.nix"]
}
```

That's it. All `.nix` files in your project are now type-checked.
