package nixparser

import (
	"fmt"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/binder"
)

// TestAllNodesHavePositions verifies that every node in the AST has a valid
// non-zero-width Loc (not NodeIsMissing), except for EndOfFile tokens.
func TestAllNodesHavePositions(t *testing.T) {
	tests := []struct {
		name string
		nix  string
	}{
		{"simple_attrset", `{ x = 1; y = "hello"; }`},
		{"function_formals", `{ stdenv, lib }: stdenv.mkDerivation { pname = "test"; version = "1.0"; }`},
		{"simple_function", `x: x + 1`},
		{"apply", `f x`},
		{"select", `a.b.c`},
		{"if_then_else", `if true then 1 else 2`},
		{"binary_ops", `1 + 2`},
		{"list", `[ 1 2 3 ]`},
		{"let_in", `let x = 1; in x`},
		{"has_attr", `a ? b`},
		{"string_interp", `"hello ${"world"}"`},
		{"unary", `!true`},
		{"attrset_merge", `a // b`},
		{"list_concat", `a ++ b`},
		{"real_mkDerivation", `{ stdenv, fetchurl }: stdenv.mkDerivation { pname = "hello"; version = "1.0"; src = fetchurl { url = "https://example.com"; hash = "sha256-abc"; }; }`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sf := ParseNixSourceFile(ast.SourceFileParseOptions{
				FileName: "/test.nix",
				Path:     "/test.nix",
			}, tt.nix)

			sourceLen := len(tt.nix)
			var missing []string
			var outOfBounds []string
			total := 0

			walkAll(sf.AsNode(), func(node *ast.Node, depth int) {
				total++
				if node.Kind == ast.KindEndOfFile {
					return // EOF is allowed to be zero-width at end
				}
				pos := node.Loc.Pos()
				end := node.Loc.End()
				if pos == end && pos >= 0 && node.Kind != ast.KindEndOfFile {
					missing = append(missing, fmt.Sprintf("  %s at pos=%d (zero-width, NodeIsMissing=true)", node.Kind, pos))
				}
				if pos < 0 || end < 0 {
					missing = append(missing, fmt.Sprintf("  %s at pos=%d..%d (negative)", node.Kind, pos, end))
				}
				if pos > sourceLen || end > sourceLen {
					outOfBounds = append(outOfBounds, fmt.Sprintf("  %s at pos=%d..%d (source len=%d)", node.Kind, pos, end, sourceLen))
				}
			})

			if len(missing) > 0 {
				t.Errorf("Found %d/%d nodes with zero-width or negative positions:\n%s",
					len(missing), total, joinLines(missing))
			}
			if len(outOfBounds) > 0 {
				t.Errorf("Found %d/%d nodes with out-of-bounds positions:\n%s",
					len(outOfBounds), total, joinLines(outOfBounds))
			}
			if len(missing) == 0 && len(outOfBounds) == 0 {
				t.Logf("All %d nodes have valid positions (source len=%d)", total, sourceLen)
			}

			// Also verify binding doesn't panic
			binder.BindSourceFile(sf)
		})
	}
}

func walkAll(node *ast.Node, fn func(*ast.Node, int)) {
	walkAllDepth(node, fn, 0)
}

func walkAllDepth(node *ast.Node, fn func(*ast.Node, int), depth int) {
	if node == nil {
		return
	}
	fn(node, depth)
	node.ForEachChild(func(child *ast.Node) bool {
		walkAllDepth(child, fn, depth+1)
		return false
	})
}

func joinLines(lines []string) string {
	result := ""
	for _, l := range lines {
		result += l + "\n"
	}
	return result
}
