package nixparser

import (
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
)

// firstArrow returns the outermost arrow function in a parsed nix file.
func firstArrow(t *testing.T, nix string) *ast.ArrowFunction {
	t.Helper()
	sf := ParseNixSourceFile(ast.SourceFileParseOptions{FileName: "/test.nix", Path: "/test.nix"}, nix)
	var arrow *ast.Node
	walkAll(sf.AsNode(), func(n *ast.Node, depth int) {
		if n.Kind == ast.KindArrowFunction && arrow == nil {
			arrow = n
		}
	})
	if arrow == nil {
		t.Fatal("expected an arrow function")
	}
	return arrow.AsArrowFunction()
}

func TestFunctionTypeAnnotationSetsReturnType(t *testing.T) {
	t.Parallel()
	nix := "# @ts: (args: { lib: any }) => { enable?: boolean }\n{ lib, ... }: { enable = true; }"
	arrow := firstArrow(t, nix)
	if arrow.Type == nil {
		t.Fatal("expected arrow function to carry a return type")
	}
	if arrow.Type.Kind != ast.KindTypeLiteral {
		t.Errorf("expected return type literal, got %s", arrow.Type.Kind.String())
	}
	param := arrow.Parameters.Nodes[0].AsParameterDeclaration()
	if param.Type == nil || param.Type.Kind != ast.KindTypeLiteral {
		t.Errorf("expected parameter typed from the annotation's first parameter")
	}
}

func TestFunctionTypeAnnotationOnAtPattern(t *testing.T) {
	t.Parallel()
	nix := "# @ts: (args: { lib: any }) => { enable?: boolean }\n{ lib, ... }@args: { enable = true; }"
	arrow := firstArrow(t, nix)
	if arrow.Type == nil {
		t.Fatal("expected arrow function to carry a return type on an @-pattern lambda")
	}
}

func TestNonFunctionAnnotationLeavesReturnTypeNil(t *testing.T) {
	t.Parallel()
	nix := "# @ts: { lib: any }\n{ lib, ... }: { enable = true; }"
	arrow := firstArrow(t, nix)
	if arrow.Type != nil {
		t.Errorf("a non-function annotation must not set a return type, got %s", arrow.Type.Kind.String())
	}
	param := arrow.Parameters.Nodes[0].AsParameterDeclaration()
	if param.Type == nil || param.Type.Kind != ast.KindTypeLiteral {
		t.Errorf("parameter typing from a plain annotation must be unchanged")
	}
}

func TestReturnTypeDoesNotLeakToInnerLambdas(t *testing.T) {
	t.Parallel()
	nix := "# @ts: (args: { lib: any }) => { f?: any }\n{ lib, ... }: { f = { x, ... }: x; }"
	sf := ParseNixSourceFile(ast.SourceFileParseOptions{FileName: "/test.nix", Path: "/test.nix"}, nix)
	var arrows []*ast.ArrowFunction
	walkAll(sf.AsNode(), func(n *ast.Node, depth int) {
		if n.Kind == ast.KindArrowFunction {
			arrows = append(arrows, n.AsArrowFunction())
		}
	})
	if len(arrows) < 2 {
		t.Fatalf("expected two arrow functions, got %d", len(arrows))
	}
	if arrows[1].Type != nil {
		t.Errorf("inner lambda must not inherit the outer return type")
	}
}
