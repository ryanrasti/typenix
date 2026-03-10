package lsptest

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/nixparser"
)

func dumpTree(t *testing.T, node *ast.Node, depth int, src string) {
	if node == nil {
		return
	}
	indent := strings.Repeat("  ", depth)
	extra := ""
	if node.Kind == ast.KindIdentifier {
		extra = " (" + node.AsIdentifier().Text + ")"
	}
	srcSnip := ""
	if node.Pos() >= 0 && node.End() <= len(src) && node.End()-node.Pos() < 40 {
		srcSnip = " src=" + strings.ReplaceAll(src[node.Pos():node.End()], "\n", "\\n")
	}
	t.Logf("%s%s [%d-%d]%s%s", indent, node.Kind.String(), node.Pos(), node.End(), extra, srcSnip)
	node.ForEachChild(func(child *ast.Node) bool {
		dumpTree(t, child, depth+1, src)
		return false
	})
}

// TestClassMemberHoverRanges verifies that hovering over individual properties
// inside a class-transformed attrset highlights just that property, not the
// entire `lib = makeExtensible'(...)` expression.
func TestClassMemberHoverRanges(t *testing.T) {
	t.Parallel()

	
	nixSrc := `let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible_ = rattrs:
    let self = rattrs self;
    in self;
  # @ts: class Lib
  lib = makeExtensible_ (self: let callLibs = file: import file { lib = self; }; in {
    trivial = callLibs ./trivial.nix;
    attrsets = callLibs ./attrsets.nix;
    platforms = self.systems.doubles;
  });
in lib`

	opts := ast.SourceFileParseOptions{FileName: "/test.nix", Path: "/test.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	tests := []struct {
		name   string
		search string
	}{
		{"trivial", "trivial = callLibs"},
		{"attrsets", "attrsets = callLibs"},
		{"platforms", "platforms = self"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			offset := strings.Index(nixSrc, tt.search)
			if offset < 0 {
				t.Fatalf("could not find %q in source", tt.search)
			}

			node := astnav.GetTouchingPropertyName(sf, offset)
			if node == nil {
				t.Fatalf("GetTouchingPropertyName(%d) returned nil", offset)
			}

			t.Logf("%s: kind=%s pos=%d end=%d text=%q",
				tt.name, node.Kind, node.Pos(), node.End(), node.Text())

			if node.Kind != ast.KindIdentifier {
				t.Errorf("expected KindIdentifier, got %s", node.Kind)
			}

			nodeLen := node.End() - node.Pos()
			if nodeLen > len(tt.name)+5 {
				t.Errorf("node range is too wide: %d-%d (len %d), expected ~%d chars for %q",
					node.Pos(), node.End(), nodeLen, len(tt.name), tt.name)
			}

			parent := node.Parent
			if parent == nil {
				t.Fatal("node has no parent")
			}
			t.Logf("  parent: kind=%s pos=%d end=%d", parent.Kind, parent.Pos(), parent.End())

			if parent.Kind != ast.KindPropertyDeclaration {
				t.Errorf("expected parent KindPropertyDeclaration, got %s", parent.Kind)
			}
		})
	}
}

// TestClassMemberHoverTypes verifies that hovering over individual class members
// gives per-property type information, not just the class type.
func TestClassMemberHoverTypes(t *testing.T) {
	t.Parallel()

	
	nixSrc := `let
  # @ts: class Foo
  foo = (x: x) (self: {
    a = 1;
    b = "hello";
    c = self.a + 2;
  });
in foo`

	p := nixProgramForHover(t, map[string]string{
		"/test.nix": nixSrc,
	})

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("no source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	tests := []struct {
		name     string
		search   string
		wantType string
	}{
		{"a", "a = 1", "number"},
		{"b", `b = "hello"`, "string"},
		{"c", "c = self", "number"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			offset := strings.Index(nixSrc, tt.search)
			if offset < 0 {
				t.Fatalf("could not find %q", tt.search)
			}

			node := astnav.GetTouchingPropertyName(file, offset)
			if node == nil {
				t.Fatalf("GetTouchingPropertyName(%d) returned nil", offset)
			}
			if node.Kind != ast.KindIdentifier {
				t.Fatalf("expected Identifier, got %s", node.Kind)
			}

			sym := c.GetSymbolAtLocation(node)
			if sym == nil {
				t.Fatalf("no symbol for %q", tt.name)
			}

			tp := c.GetTypeOfSymbolAtLocation(sym, node)
			if tp == nil {
				t.Fatalf("no type for %q", tt.name)
			}

			typeStr := c.TypeToString(tp)
			t.Logf("%s: type=%q", tt.name, typeStr)

			if typeStr != tt.wantType {
				t.Errorf("type of %s = %q, want %q", tt.name, typeStr, tt.wantType)
			}
		})
	}
}

// TestClassTransformPreservesOuterCall verifies that when a class annotation is
// on a binding like `lib = makeExtensible_(self: ...)`, the outer function call
// to makeExtensible_ is preserved in the emitted AST so that:
// 1. Hovering over makeExtensible_ resolves to its symbol
// 2. The class replaces only the lambda argument, not the entire RHS
func TestClassTransformPreservesOuterCall(t *testing.T) {
	t.Parallel()

	
	nixSrc := `let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible_ = rattrs:
    let self = rattrs self;
    in self;
  # @ts: class Lib
  lib = makeExtensible_ (self: {
    a = 1;
    b = "hello";
  });
in lib`

	opts := ast.SourceFileParseOptions{FileName: "/test.nix", Path: "/test.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	// Dump AST to see what's emitted
	t.Log("=== AST DUMP ===")
	dumpTree(t, sf.AsNode(), 0, nixSrc)

	// The makeExtensible_ identifier should be present somewhere in the AST
	// (currently the class transform removes the entire call)
	makeExtOffset := strings.Index(nixSrc, "makeExtensible_ (self")
	if makeExtOffset < 0 {
		t.Fatal("could not find 'makeExtensible_ (self' in source")
	}

	node := astnav.GetTouchingPropertyName(sf, makeExtOffset)
	if node == nil {
		t.Fatalf("GetTouchingPropertyName(%d) returned nil for makeExtensible_ at call site", makeExtOffset)
	}

	nodeText := ""
	if node.Kind == ast.KindIdentifier {
		nodeText = node.AsIdentifier().Text
	}
	t.Logf("at call site: kind=%s text=%q pos=%d-%d", node.Kind, nodeText, node.Pos(), node.End())

	// Should find the makeExtensible_ identifier, not lib or something else
	if node.Kind != ast.KindIdentifier {
		t.Fatalf("expected Identifier at makeExtensible_ call site, got %s — class transform removed the outer call entirely", node.Kind)
	}
	if node.AsIdentifier().Text != "makeExtensible_" {
		t.Errorf("expected identifier text 'makeExtensible_', got %q", node.AsIdentifier().Text)
	}
}

// TestClassTransformOuterCallHoverType verifies that hovering over makeExtensible_
// at the call site resolves to its symbol and shows its type.
func TestClassTransformOuterCallHoverType(t *testing.T) {
	t.Parallel()

	
	nixSrc := `let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible_ = rattrs:
    let self = rattrs self;
    in self;
  # @ts: class Lib
  lib = makeExtensible_ (self: {
    a = 1;
    b = "hello";
  });
in lib`

	p := nixProgramForHover(t, map[string]string{
		"/test.nix": nixSrc,
	})

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("no source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Hover over makeExtensible_ at the call site
	makeExtOffset := strings.Index(nixSrc, "makeExtensible_ (self")
	if makeExtOffset < 0 {
		t.Fatal("could not find call site")
	}

	node := astnav.GetTouchingPropertyName(file, makeExtOffset)
	if node == nil {
		t.Fatalf("GetTouchingPropertyName(%d) returned nil", makeExtOffset)
	}

	nodeText := ""
	if node.Kind == ast.KindIdentifier {
		nodeText = node.AsIdentifier().Text
	}
	t.Logf("node: kind=%s text=%q pos=%d-%d", node.Kind, nodeText, node.Pos(), node.End())

	if node.Kind != ast.KindIdentifier {
		t.Fatalf("expected Identifier, got %s — class transform removed the outer call entirely", node.Kind)
	}
	if node.AsIdentifier().Text != "makeExtensible_" {
		t.Fatalf("expected 'makeExtensible_', got %q", node.AsIdentifier().Text)
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("GetSymbolAtLocation returned nil — hover over makeExtensible_ at call site shows nothing")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("no type for makeExtensible_")
	}

	typeStr := c.TypeToString(tp)
	t.Logf("makeExtensible_ type: %s", typeStr)

	// Should have its annotated generic type, not 'any'
	if typeStr == "any" {
		t.Error("makeExtensible_ type is 'any', expected its annotated type")
	}
}
