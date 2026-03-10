package nixparser

import (
	"strings"
	"testing"
)

func TestImportLiteralPath(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `import ./foo.nix`)
	t.Log("got:", got)
	// Should emit: builtins.import("./foo.nix") as typeof import("./foo.nix")["default"]
	if !strings.Contains(got, "builtins.import") {
		t.Errorf("expected builtins.import call, got: %s", got)
	}
	if !strings.Contains(got, `import("./foo.nix")`) {
		t.Errorf("expected import type with path, got: %s", got)
	}
	if !strings.Contains(got, `"default"`) {
		t.Errorf(`expected ["default"] access, got: %s`, got)
	}
}

func TestImportRelativePath(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `import ../lib/foo.nix`)
	t.Log("got:", got)
	if !strings.Contains(got, `import("../lib/foo.nix")`) {
		t.Errorf("expected import type with relative path, got: %s", got)
	}
}

func TestImportNonLiteralPath(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `import path`)
	t.Log("got:", got)
	// Should emit: builtins.import(path)
	if !strings.Contains(got, "builtins.import(path)") {
		t.Errorf("expected builtins.import(path), got: %s", got)
	}
	// Should NOT have an import type assertion
	if strings.Contains(got, "typeof") {
		t.Errorf("expected no typeof import type for non-literal path, got: %s", got)
	}
}

func TestBuiltinsImportLiteralPath(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `builtins.import ./foo.nix`)
	t.Log("got:", got)
	if !strings.Contains(got, `import("./foo.nix")`) {
		t.Errorf("expected import type with path, got: %s", got)
	}
	if !strings.Contains(got, `"default"`) {
		t.Errorf(`expected ["default"] access, got: %s`, got)
	}
}

func TestImportShadowed(t *testing.T) {
	t.Parallel()
	// When `import` is shadowed in a let binding, it should NOT be treated as the builtin.
	got := emitNix(t, `let import = x: x; in import 5`)
	t.Log("got:", got)
	// Should be a regular call (sanitized to _import), not builtins.import
	if strings.Contains(got, "builtins.import") {
		t.Errorf("shadowed import should not produce builtins.import, got: %s", got)
	}
}

func TestImportInFunctionBody(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ lib }: import ./foo.nix`)
	t.Log("got:", got)
	if !strings.Contains(got, `import("./foo.nix")`) {
		t.Errorf("expected import type in function body, got: %s", got)
	}
}

func TestImportAppliedToArgs(t *testing.T) {
	t.Parallel()
	// `import ./foo.nix { lib = 1; }` is a chained apply:
	// outer: (import ./foo.nix) { lib: 1 }
	// The inner import should produce the type assertion, outer wraps in a call.
	got := emitNix(t, `import ./foo.nix { lib = 1; }`)
	t.Log("got:", got)
	if !strings.Contains(got, `import("./foo.nix")`) {
		t.Errorf("expected import type for inner import, got: %s", got)
	}
}

// TestImportModuleResolution verifies that `import ./foo.nix` produces an AST
// with a phantom type brand containing an ImportType node for "./foo.nix".
// Module resolution now happens via the checker's nix fallback (resolving
// relative .nix paths directly from the program's file map), not via sf.Imports().
func TestImportModuleResolution(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `import ./foo.nix`)
	if !strings.Contains(got, `import("./foo.nix")`) {
		t.Errorf("expected import type for ./foo.nix in emitted output, got: %s", got)
	}
}

func TestImportMultipleModuleResolution(t *testing.T) {
	t.Parallel()
	nix := `
let
  a = import ./a.nix;
  b = import ./b.nix;
in
  a b
`
	got := emitNix(t, nix)
	if !strings.Contains(got, `import("./a.nix")`) {
		t.Errorf("expected import type for ./a.nix, got: %s", got)
	}
	if !strings.Contains(got, `import("./b.nix")`) {
		t.Errorf("expected import type for ./b.nix, got: %s", got)
	}
}

func TestImportNonLiteralNoModuleResolution(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `import path`)
	// Non-literal import (variable) should not produce a phantom type brand
	if strings.Contains(got, `__import`) {
		t.Errorf("non-literal import should not produce __import brand, got: %s", got)
	}
}
