package nixtest

import (
	"testing"
)

// TestFormalsWholeTypeAnnotation verifies that `# @ts: Type` before `{ ... }:`
// annotates the whole parameter type.
func TestFormalsWholeTypeAnnotation(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
interface Foo { x: number; y: string; }
`,
		"/test.nix": `
# @ts: Foo
{ x, y }:
x
`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	typ := exprTypeAtIdentifier(t, p, c, "/test.nix", "x,")
	t.Logf("x type: %s", typ)
	if typ != "number" {
		t.Errorf("expected x: number, got: %s", typ)
	}

	typ2 := exprTypeAtIdentifier(t, p, c, "/test.nix", "y }")
	t.Logf("y type: %s", typ2)
	if typ2 != "string" {
		t.Errorf("expected y: string, got: %s", typ2)
	}
}

// TestFormalsWholeTypeAnnotationWithTSBlock verifies it works with a type
// defined in a @ts block (module-scoped, not global).
func TestFormalsWholeTypeAnnotationWithTSBlock(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
`,
		"/test.nix": `/* @ts:
interface Foo { x: number; y: string; }
*/
# @ts: Foo
{ x, y }:
x
`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	typ := exprTypeAtIdentifier(t, p, c, "/test.nix", "x,")
	t.Logf("x type: %s", typ)
	if typ != "number" {
		t.Errorf("expected x: number, got: %s", typ)
	}
}

// TestFormalsWholeTypeAnnotationWithImport verifies that # @ts: Type works
// when the type is imported via a @ts block (the real-world pattern).
func TestFormalsWholeTypeAnnotationWithImport(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
`,
		"/types.nix": `/* @ts:
export interface MyPkgs { lib: number; stdenv: string; }
*/
{ lib = 1; stdenv = "hello"; }
`,
		"/test.nix": `/* @ts:
import type { MyPkgs } from "./types.nix";
*/
# @ts: MyPkgs
{ lib, stdenv }:
lib
`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	typ := exprTypeAtIdentifier(t, p, c, "/test.nix", "lib,")
	t.Logf("lib type: %s", typ)
	if typ != "number" {
		t.Errorf("expected lib: number, got: %s", typ)
	}

	typ2 := exprTypeAtIdentifier(t, p, c, "/test.nix", "stdenv }")
	t.Logf("stdenv type: %s", typ2)
	if typ2 != "string" {
		t.Errorf("expected stdenv: string, got: %s", typ2)
	}
}
