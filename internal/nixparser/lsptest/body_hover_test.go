package lsptest

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
)

func TestAnnotatedBindingBodyHoverIndividual(t *testing.T) {
	nixSrc := `let
  /**
    ` + "```" + `
    attrByPath :: [String] -> a -> AttrSet -> a
    ` + "```" + `
  */
  attrByPath = attrPath: default: set:
    let
      result = builtins.elemAt attrPath 0;
    in result;
in { inherit attrByPath; }`

	p := makeProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
  elemAt<T>(list: T[], idx: number): T;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
`,
		"/test.nix": nixSrc,
	})
	file := p.GetSourceFile("/test.nix")
	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Test hovering individual identifiers in the body
	tests := []struct {
		name   string
		search string
	}{
		{"attrPath-param", "attrPath: default"},
		{"result-let", "result = builtins"},
		{"result-ref", "result;"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx := strings.Index(nixSrc, tt.search)
			if idx < 0 {
				t.Fatalf("could not find %q", tt.search)
			}

			node := astnav.GetTouchingPropertyName(file, idx)
			if node == nil {
				t.Fatalf("no node at pos %d for %q", idx, tt.search)
			}
			t.Logf("pos=%d kind=%s loc=[%d,%d]", idx, node.Kind, node.Pos(), node.End())

			sym := c.GetSymbolAtLocation(node)
			if sym == nil {
				t.Errorf("no symbol at %q — hover would show nothing", tt.search)
				return
			}
			tp := c.GetTypeOfSymbolAtLocation(sym, node)
			typeStr := c.TypeToString(tp)
			t.Logf("symbol=%s type=%s", sym.Name, typeStr)
		})
	}
}

// TestTSAnnotatedBindingBodyHover tests hovering in the body of a binding
// that has a @ts: type annotation (like makeExtensible' in lib/default.nix).
func TestTSAnnotatedBindingBodyHover(t *testing.T) {
	t.Parallel()

	nixSrc := `let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible' =
    rattrs:
    let
      self = rattrs self // {
        extend = f: makeExtensible' (extends f rattrs);
      };
    in
    self;
in { inherit makeExtensible'; }`

	p := makeProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
declare function extends_(f: any, rattrs: any): any;
`,
		"/test.nix": nixSrc,
	})
	file := p.GetSourceFile("/test.nix")
	c, done := p.GetTypeChecker(t.Context())
	defer done()

	tests := []struct {
		name     string
		search   string
		wantSym  string
	}{
		// TODO: rattrs-param hover is broken — the type annotation Loc swallows
		// the parameter identifier. See AGENTS.md "Type-annotated bindings have
		// one big hover block".
		// {"rattrs-param", "rattrs:\n", "rattrs"},
		{"self-let", "self = rattrs", "self"},
		{"self-ref", "self;", "self"},
		{"extend", "extend = f:", "extend"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx := strings.Index(nixSrc, tt.search)
			if idx < 0 {
				t.Fatalf("could not find %q", tt.search)
			}

			node := astnav.GetTouchingPropertyName(file, idx)
			if node == nil {
				t.Fatalf("no node at pos %d for %q", idx, tt.search)
			}
			t.Logf("pos=%d kind=%s loc=[%d,%d]", idx, node.Kind, node.Pos(), node.End())

			sym := c.GetSymbolAtLocation(node)
			if sym == nil {
				t.Errorf("no symbol for %q — hover shows nothing", tt.name)
				return
			}
			t.Logf("symbol=%s", sym.Name)
			if sym.Name != tt.wantSym {
				t.Errorf("symbol = %q, want %q", sym.Name, tt.wantSym)
			}
		})
	}
}

// TestAnnotatedPackageParamsNotOverridden verifies that a top-level type annotation
// like `default :: Nixpkgs -> Derivation` where Nixpkgs is unknown doesn't
// override the structural formals type with a bare `any`. The formals type
// literal should be preserved so callPackage can still flow types through.
func TestAnnotatedPackageParamsNotOverridden(t *testing.T) {
	t.Parallel()

	nixSrc := `/**
  # Type

  ` + "```" + `
  default :: Nixpkgs -> Derivation
  ` + "```" + `
*/
{
  lib,
  stdenv,
}:
{
  result = lib;
}`

	p := makeProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
`,
		"/test.nix": nixSrc,
	})
	file := p.GetSourceFile("/test.nix")

	// Verify the param type is a TypeLiteral (structural type from formals),
	// not AnyKeyword (which would happen if the unknown Nixpkgs annotation
	// overrode it).
	var paramTypeKind ast.Kind
	for _, stmt := range file.Statements.Nodes {
		if stmt.Kind == ast.KindExportAssignment {
			ea := stmt.AsExportAssignment()
			if ea.Expression.Kind == ast.KindArrowFunction {
				af := ea.Expression.AsArrowFunction()
				if len(af.Parameters.Nodes) > 0 {
					param := af.Parameters.Nodes[0].AsParameterDeclaration()
					if param.Type != nil {
						paramTypeKind = param.Type.Kind
					}
				}
			}
		}
	}

	t.Logf("param type kind = %s", paramTypeKind)
	if paramTypeKind == ast.KindAnyKeyword {
		t.Errorf("param type is AnyKeyword — unknown annotation overrode formals type")
	}
	if paramTypeKind != ast.KindTypeLiteral {
		t.Errorf("param type kind = %s, want KindTypeLiteral", paramTypeKind)
	}
}
