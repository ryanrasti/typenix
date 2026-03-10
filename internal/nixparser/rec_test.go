package nixparser

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
)

func TestRecBasic(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `rec { version = "1.0"; name = "hello-${version}"; }`)
	t.Log("emitted:\n" + got)
	// Should have let declarations (rec uses IIFE with var)
	if !strings.Contains(got, `var version = "1.0"`) {
		t.Errorf("expected var version declaration, got:\n%s", got)
	}
	// version should be resolvable inside string interpolation
	if !strings.Contains(got, "version") {
		t.Errorf("expected version reference, got:\n%s", got)
	}
	// Should return object with shorthand properties
	if !strings.Contains(got, "return") {
		t.Errorf("expected return statement in IIFE, got:\n%s", got)
	}
}

func TestRecSelfReference(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `rec { pname = "test"; version = "2.0"; src = fetchurl { url = "https://example.com/${pname}-${version}.tar.gz"; }; }`)
	t.Log("emitted:\n" + got)
	// pname and version should be declared as let, available to src
	if !strings.Contains(got, `var pname = "test"`) {
		t.Errorf("expected var pname, got:\n%s", got)
	}
	if !strings.Contains(got, `var version = "2.0"`) {
		t.Errorf("expected var version, got:\n%s", got)
	}
}

func TestRecShadowsOuterScope(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ lib }:
let
  x = 1;
in
rec { x = 2; y = x + 1; }`)
	t.Log("emitted:\n" + got)
	// Inside rec, x refers to rec's x (= 2), not the let-bound x (= 1).
	// The IIFE should have `var x = 2` and `var y = x + 1`.
	if !strings.Contains(got, "var x = 2") {
		t.Errorf("expected var x = 2 in rec, got:\n%s", got)
	}
	if !strings.Contains(got, "var y = x + 1") {
		t.Errorf("expected var y = x + 1, got:\n%s", got)
	}
}

func TestRecWithInherit(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ pname }: rec { inherit pname; version = "1.0"; fullName = "${pname}-${version}"; }`)
	t.Log("emitted:\n" + got)
	// inherit pname should produce shorthand in the return object
	if !strings.Contains(got, "pname") {
		t.Errorf("expected pname in output, got:\n%s", got)
	}
	if !strings.Contains(got, "version") {
		t.Errorf("expected version in output, got:\n%s", got)
	}
}

func TestRecWithInheritFrom(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ src }: rec { inherit (src) version; name = "pkg-${version}"; }`)
	t.Log("emitted:\n" + got)
	if !strings.Contains(got, "src.version") {
		t.Errorf("expected src.version from inherit, got:\n%s", got)
	}
	// version should be in scope for name's interpolation
	if !strings.Contains(got, "version") {
		t.Errorf("expected version reference, got:\n%s", got)
	}
}

func TestRecIsIIFE(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `rec { a = 1; b = a; }`)
	t.Log("emitted:\n" + got)
	// Should be wrapped in IIFE
	if !strings.Contains(got, "(() =>") || !strings.Contains(got, ")()") {
		t.Errorf("expected IIFE wrapping, got:\n%s", got)
	}
}

func TestRecEmpty(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `rec { }`)
	t.Log("emitted:\n" + got)
	// Should still work even if empty
	if !strings.Contains(got, "return") {
		t.Errorf("expected return in IIFE, got:\n%s", got)
	}
}

func TestRecPositions(t *testing.T) {
	t.Parallel()
	nix := `rec { version = "1.0"; name = version; }`
	sf := ParseNixSourceFile(ast.SourceFileParseOptions{
		FileName: "/test.nix",
		Path:     "/test.nix",
	}, nix)

	sourceLen := len(nix)
	var bad []string
	walkAll(sf.AsNode(), func(node *ast.Node, depth int) {
		if node.Kind == ast.KindEndOfFile {
			return
		}
		pos := node.Loc.Pos()
		end := node.Loc.End()
		if pos < 0 || end < 0 || pos > sourceLen || end > sourceLen {
			bad = append(bad, node.Kind.String()+" out-of-range")
		}
	})
	if len(bad) > 0 {
		t.Errorf("bad positions: %v", bad)
	}
}

func TestRecNestedAttrpath(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `rec { meta.description = "hello"; meta.license = "MIT"; version = "1.0"; }`)
	t.Log("emitted:\n" + got)
	// Nested attrpaths in rec should still work
	if !strings.Contains(got, "version") {
		t.Errorf("expected version, got:\n%s", got)
	}
	if !strings.Contains(got, "meta") {
		t.Errorf("expected meta, got:\n%s", got)
	}
}

func TestNonRecUnchanged(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ a = 1; b = 2; }`)
	t.Log("emitted:\n" + got)
	// Regular attrsets should NOT use IIFE
	if strings.Contains(got, "(() =>") {
		t.Errorf("non-rec attrset should not use IIFE, got:\n%s", got)
	}
}

func TestRecMkDerivationPattern(t *testing.T) {
	t.Parallel()
	// The most common nixpkgs pattern: stdenv.mkDerivation rec { ... }
	got := emitNix(t, `{ stdenv, fetchurl }:
stdenv.mkDerivation rec {
  pname = "hello";
  version = "2.12";
  src = fetchurl {
    url = "https://example.com/${pname}-${version}.tar.gz";
  };
}`)
	t.Log("emitted:\n" + got)
	if !strings.Contains(got, `var pname = "hello"`) {
		t.Errorf("expected var pname in rec IIFE, got:\n%s", got)
	}
	if !strings.Contains(got, `var version = "2.12"`) {
		t.Errorf("expected var version in rec IIFE, got:\n%s", got)
	}
}
