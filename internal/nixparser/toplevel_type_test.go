package nixparser

import (
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
)

func TestTopLevelTypeAnnotation(t *testing.T) {
	t.Parallel()
	// Nix doc-type annotation with a known type (Derivation) as return type.
	// Unknown types (like Nixpkgs) fall back to `any`, which causes the
	// inline type literal to be used instead. Use a known type to test.
	nix := `/**
  # Type

  ` + "```" + `
  default :: Any -> Derivation
  ` + "```" + `
*/
{ lib, stdenv }: stdenv.mkDerivation { pname = "test"; version = "1.0"; }`

	sf := ParseNixSourceFile(ast.SourceFileParseOptions{
		FileName: "/test.nix",
		Path:     "/test.nix",
	}, nix)

	// Find the first arrow function's parameter
	var paramType *ast.Node
	walkAll(sf.AsNode(), func(n *ast.Node, depth int) {
		if n.Kind == ast.KindParameter && paramType == nil {
			paramType = n.AsParameterDeclaration().Type
		}
	})

	if paramType == nil {
		t.Fatal("expected parameter to have a type")
	}

	// "Any" maps to KindAnyKeyword, which is then skipped (not more specific
	// than the inline type). So the inline TypeLiteral from the formals is used.
	if paramType.Kind != ast.KindTypeLiteral {
		t.Errorf("expected TypeLiteral (formals fallback), got %s", paramType.Kind.String())
	}
}

func TestTopLevelTypeNotAppliedToInnerFunctions(t *testing.T) {
	t.Parallel()
	// The top-level sig should only apply to the outermost function,
	// not to inner functions like finalAttrs =>
	nix := `/**
  # Type

  ` + "```" + `
  default :: Any -> Derivation
  ` + "```" + `
*/
{ stdenv }:
stdenv.mkDerivation (finalAttrs: {
  pname = "test";
  version = "1.0";
})`

	sf := ParseNixSourceFile(ast.SourceFileParseOptions{
		FileName: "/test.nix",
		Path:     "/test.nix",
	}, nix)

	// Count parameters — first should be typed from formals, second (finalAttrs) should be any
	var params []*ast.Node
	walkAll(sf.AsNode(), func(n *ast.Node, depth int) {
		if n.Kind == ast.KindParameter {
			params = append(params, n)
		}
	})

	if len(params) < 2 {
		t.Fatalf("expected at least 2 parameters, got %d", len(params))
	}

	// First param: should be TypeLiteral (inline formals type)
	p0Type := params[0].AsParameterDeclaration().Type
	if p0Type == nil {
		t.Fatal("first param should have a type")
	}
	if p0Type.Kind != ast.KindTypeLiteral {
		t.Errorf("first param should be TypeLiteral, got %s", p0Type.Kind)
	}

	// Second param (finalAttrs): should be any, not a type reference
	p1Type := params[1].AsParameterDeclaration().Type
	if p1Type != nil && p1Type.Kind == ast.KindTypeReference {
		t.Error("inner function param should NOT have a type reference from top-level sig")
	}
}

func TestNoTopLevelAnnotation(t *testing.T) {
	t.Parallel()
	// Without annotation, param gets the inline type literal
	nix := `{ lib, stdenv }: stdenv.mkDerivation { pname = "test"; version = "1.0"; }`

	sf := ParseNixSourceFile(ast.SourceFileParseOptions{
		FileName: "/test.nix",
		Path:     "/test.nix",
	}, nix)

	var paramType *ast.Node
	walkAll(sf.AsNode(), func(n *ast.Node, depth int) {
		if n.Kind == ast.KindParameter && paramType == nil {
			paramType = n.AsParameterDeclaration().Type
		}
	})

	if paramType == nil {
		t.Fatal("expected parameter to have a type")
	}

	// Should be an inline TypeLiteral, NOT a TypeReference
	if paramType.Kind != ast.KindTypeLiteral {
		t.Errorf("expected TypeLiteral (inline), got %s", paramType.Kind.String())
	}
}
