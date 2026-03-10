package nixparser

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
)

// findVarDecl walks the AST to find a VariableDeclaration with the given name.
func findVarDecl(node *ast.Node, name string) *ast.Node {
	var found *ast.Node
	walkAll(node, func(n *ast.Node, depth int) {
		if found != nil {
			return
		}
		if n.Kind == ast.KindVariableDeclaration {
			decl := n.AsVariableDeclaration()
			if decl.Name() != nil && decl.Name().Kind == ast.KindIdentifier {
				if decl.Name().AsIdentifier().Text == name {
					found = n
				}
			}
		}
	})
	return found
}

func TestDocTypeInLetBinding(t *testing.T) {
	t.Parallel()
	nix := `{ }:
let
  /**
    Join strings.

    # Type

    ` + "```" + `
    join :: String -> [String] -> String
    ` + "```" + `
  */
  join = x: y: x;
in
join "," ["a" "b"]`
	sf := ParseNixSourceFile(ast.SourceFileParseOptions{
		FileName: "/test.nix",
		Path:     "/test.nix",
	}, nix)

	decl := findVarDecl(sf.AsNode(), "join")
	if decl == nil {
		t.Fatal("expected to find 'join' variable declaration")
	}
	typeNode := decl.AsVariableDeclaration().Type
	if typeNode == nil {
		t.Fatal("expected type annotation on 'join', got nil")
	}
	t.Logf("join type kind: %s", typeNode.Kind.String())
	if typeNode.Kind != ast.KindFunctionType {
		t.Errorf("expected FunctionType, got %s", typeNode.Kind.String())
	}
}

func TestDocTypeInRecBinding(t *testing.T) {
	t.Parallel()
	nix := `rec {
  /**
    Trim whitespace.

    # Type

    ` + "```" + `
    trim :: String -> String
    ` + "```" + `
  */
  trim = s: s;
}`
	sf := ParseNixSourceFile(ast.SourceFileParseOptions{
		FileName: "/test.nix",
		Path:     "/test.nix",
	}, nix)

	decl := findVarDecl(sf.AsNode(), "trim")
	if decl == nil {
		t.Fatal("expected to find 'trim' variable declaration")
	}
	typeNode := decl.AsVariableDeclaration().Type
	if typeNode == nil {
		t.Fatal("expected type annotation on 'trim', got nil")
	}
	t.Logf("trim type kind: %s", typeNode.Kind.String())
	if typeNode.Kind != ast.KindFunctionType {
		t.Errorf("expected FunctionType, got %s", typeNode.Kind.String())
	}
}

func TestDocTypeGenerics(t *testing.T) {
	t.Parallel()
	nix := `{ }:
let
  /**
    Optional.

    # Type

    ` + "```" + `
    optional :: Bool -> a -> [a]
    ` + "```" + `
  */
  optional = cond: val: if cond then [val] else [];
in
optional true 1`
	sf := ParseNixSourceFile(ast.SourceFileParseOptions{
		FileName: "/test.nix",
		Path:     "/test.nix",
	}, nix)

	decl := findVarDecl(sf.AsNode(), "optional")
	if decl == nil {
		t.Fatal("expected to find 'optional' variable declaration")
	}
	typeNode := decl.AsVariableDeclaration().Type
	if typeNode == nil {
		t.Fatal("expected type annotation on 'optional', got nil")
	}
	// Should be a FunctionType with type parameters
	if typeNode.Kind != ast.KindFunctionType {
		t.Errorf("expected FunctionType, got %s", typeNode.Kind.String())
	}
	ft := typeNode.AsFunctionTypeNode()
	if ft.TypeParameters == nil || len(ft.TypeParameters.Nodes) == 0 {
		t.Error("expected generic type parameters on 'optional'")
	} else {
		t.Logf("optional has %d type params", len(ft.TypeParameters.Nodes))
	}
}

func TestDocTypeMultipleBindings(t *testing.T) {
	t.Parallel()
	nix := `rec {
  /**
    Foo.
    # Type
    ` + "```" + `
    foo :: String -> String
    ` + "```" + `
  */
  foo = x: x;

  /**
    Bar.
    # Type
    ` + "```" + `
    bar :: Int -> Int
    ` + "```" + `
  */
  bar = x: x;
}`
	sf := ParseNixSourceFile(ast.SourceFileParseOptions{
		FileName: "/test.nix",
		Path:     "/test.nix",
	}, nix)

	fooDecl := findVarDecl(sf.AsNode(), "foo")
	if fooDecl == nil {
		t.Fatal("expected 'foo' decl")
	}
	if fooDecl.AsVariableDeclaration().Type == nil {
		t.Error("expected type on 'foo'")
	}

	barDecl := findVarDecl(sf.AsNode(), "bar")
	if barDecl == nil {
		t.Fatal("expected 'bar' decl")
	}
	if barDecl.AsVariableDeclaration().Type == nil {
		t.Error("expected type on 'bar'")
	}
}

func TestNoDocTypeStillWorks(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ }:
let
  x = 1;
in
x + 1`)
	t.Log("emitted:\n" + got)
	if !strings.Contains(got, "var x = 1") {
		t.Errorf("expected var x = 1 (no type), got:\n%s", got)
	}
}
