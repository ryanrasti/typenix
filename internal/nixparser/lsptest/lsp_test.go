package lsptest

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/ls/lsutil"
	"github.com/microsoft/typescript-go/internal/nixparser"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

const testNixContent = `{ lib, stdenv }:
stdenv.mkDerivation {
  pname = "test";
  version = "1.0";
}
`

func parseNixFile(t *testing.T) *ast.SourceFile {
	t.Helper()
	opts := ast.SourceFileParseOptions{FileName: "/test.nix", Path: "/test.nix"}
	return nixparser.ParseNixSourceFile(opts, testNixContent)
}

// TestNixGetTokenAtPosition exercises the exact panic path in getTokenAtPosition
// where the scanner loop tries to tokenize non-TS source text.
func TestNixGetTokenAtPosition(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	// Test various positions throughout the file
	for pos := 0; pos < len(testNixContent); pos++ {
		token := astnav.GetTokenAtPosition(sf, pos)
		if token == nil {
			t.Errorf("GetTokenAtPosition(%d) returned nil", pos)
		}
	}
}

// TestNixGetTouchingToken exercises GetTouchingToken which also uses the scanner.
func TestNixGetTouchingToken(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	for pos := 0; pos < len(testNixContent); pos++ {
		token := astnav.GetTouchingToken(sf, pos)
		if token == nil {
			t.Errorf("GetTouchingToken(%d) returned nil", pos)
		}
	}
}

// TestNixGetTouchingPropertyName exercises GetTouchingPropertyName.
func TestNixGetTouchingPropertyName(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	for pos := 0; pos < len(testNixContent); pos++ {
		// Should not panic; may return nil
		astnav.GetTouchingPropertyName(sf, pos)
	}
}

// TestNixFindPrecedingToken exercises FindPrecedingToken which uses findRightmostValidToken.
func TestNixFindPrecedingToken(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	for pos := 0; pos <= len(testNixContent); pos++ {
		// Should not panic; may return nil for positions at start
		astnav.FindPrecedingToken(sf, pos)
	}
}

// TestNixFindNextToken exercises FindNextToken which uses the scanner.
func TestNixFindNextToken(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	// Get a token to use as the previousToken argument
	token := astnav.GetTokenAtPosition(sf, 0)
	if token == nil {
		t.Skip("no token found at position 0")
	}
	// Should not panic
	astnav.FindNextToken(token, sf.AsNode(), sf)
}

// TestNixFindChildOfKind exercises FindChildOfKind which uses the scanner.
func TestNixFindChildOfKind(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	// Try finding various token kinds; should not panic
	for _, kind := range []ast.Kind{
		ast.KindOpenBraceToken,
		ast.KindCloseBraceToken,
		ast.KindColonToken,
		ast.KindIdentifier,
		ast.KindStringLiteral,
	} {
		astnav.FindChildOfKind(sf.AsNode(), kind, sf)
	}
}

// TestNixGetStartOfNode exercises GetStartOfNode which uses the scanner.
func TestNixGetStartOfNode(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	token := astnav.GetTokenAtPosition(sf, 5)
	if token == nil {
		t.Skip("no token at position 5")
	}
	// Should not panic and should return a valid position
	start := astnav.GetStartOfNode(token, sf, false)
	if start < 0 || start > len(testNixContent) {
		t.Errorf("GetStartOfNode returned invalid position: %d", start)
	}
}

// TestNixGetLastChild exercises lsutil.GetLastChild which uses the scanner.
func TestNixGetLastChild(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	// Should not panic
	lsutil.GetLastChild(sf.AsNode(), sf)
}

// TestNixGetLastToken exercises lsutil.GetLastToken which uses GetLastChild.
func TestNixGetLastToken(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	// Should not panic
	lsutil.GetLastToken(sf.AsNode(), sf)
}

// TestNixGetFirstToken exercises lsutil.GetFirstToken which uses the scanner.
func TestNixGetFirstToken(t *testing.T) {
	t.Parallel()
	sf := parseNixFile(t)
	// Should not panic
	lsutil.GetFirstToken(sf.AsNode(), sf)
}

// TestNixDotTokenForCompletions verifies that dot tokens in property access
// expressions (e.g. lib.licenses) are discoverable by FindPrecedingToken.
// Without this, completions after "lib." would not trigger property access mode.
func TestNixDotTokenForCompletions(t *testing.T) {
	t.Parallel()
	//                    0         1         2
	//                    0123456789012345678901234
	const nixSrc = `lib.licenses.agpl3Only`
	opts := ast.SourceFileParseOptions{FileName: "/dot.nix", Path: "/dot.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	// Dot positions: lib[3].licenses[12].agpl3Only
	dotPositions := []int{3, 12}
	for _, dotPos := range dotPositions {
		// FindPrecedingToken at the position right after the dot should find the dot
		token := astnav.FindPrecedingToken(sf, dotPos+1)
		if token == nil {
			t.Errorf("FindPrecedingToken(%d) returned nil, want DotToken", dotPos+1)
			continue
		}
		if token.Kind != ast.KindDotToken {
			t.Errorf("FindPrecedingToken(%d) returned %s, want DotToken", dotPos+1, token.Kind)
		}
	}
}

// TestNixStringInterpolationHover verifies that identifiers inside string
// interpolations (e.g. "${placeholder "out"}") are discoverable by the AST walker.
func TestNixStringInterpolationHover(t *testing.T) {
	t.Parallel()
	const nixSrc = `"${placeholder "out"}/bin/redis-server"`
	opts := ast.SourceFileParseOptions{FileName: "/interp.nix", Path: "/interp.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	offset := strings.Index(nixSrc, "placeholder")
	if offset < 0 {
		t.Fatal("could not find 'placeholder' in source")
	}
	token := astnav.GetTouchingToken(sf, offset)
	if token == nil {
		t.Fatalf("GetTouchingToken(%d) returned nil for 'placeholder'", offset)
	}
	if token.Kind != ast.KindIdentifier {
		t.Errorf("GetTouchingToken(%d) returned %s, want Identifier", offset, token.Kind)
	}
}

// TestNixPropertyAccessHover verifies that hovering on each part of a dotted
// property access (e.g. lib.licenses.agpl3Only) resolves to a token, not a
// containing non-token node. This tests that PropertyAccessExpression ranges
// cover the full expression including the left-hand side.
func TestNixPropertyAccessHover(t *testing.T) {
	t.Parallel()
	//                    0         1         2
	//                    0123456789012345678901234
	const nixSrc = `lib.licenses.agpl3Only`
	opts := ast.SourceFileParseOptions{FileName: "/hover.nix", Path: "/hover.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	tests := []struct {
		name   string
		offset int // byte offset into nixSrc
		want   string
	}{
		{"lib", strings.Index(nixSrc, "lib"), "lib"},
		{"licenses", strings.Index(nixSrc, "licenses"), "licenses"},
		{"agpl3Only", strings.Index(nixSrc, "agpl3Only"), "agpl3Only"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := astnav.GetTouchingToken(sf, tt.offset)
			if token == nil {
				t.Fatalf("GetTouchingToken(%d) returned nil for %q", tt.offset, tt.name)
			}
			if token.Kind != ast.KindIdentifier {
				t.Errorf("GetTouchingToken(%d) returned %s, want Identifier", tt.offset, token.Kind)
			}
		})
	}
}

// TestNixTSBlockParsing verifies that /* @ts: ... */ blocks produce TS statements in the AST.
func TestNixTSBlockParsing(t *testing.T) {
	t.Parallel()
	const nixSrc = `/* @ts:
export type Foo = string;
*/
{ lib }: lib`
	opts := ast.SourceFileParseOptions{FileName: "/tsblock.nix", Path: "/tsblock.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	stmts := sf.Statements
	if len(stmts.Nodes) < 2 {
		t.Fatalf("expected at least 2 statements (type alias + export default), got %d", len(stmts.Nodes))
	}

	// First statement should be a TypeAliasDeclaration (export type Foo = string)
	first := stmts.Nodes[0]
	if first.Kind != ast.KindTypeAliasDeclaration {
		t.Errorf("first statement kind = %s, want TypeAliasDeclaration", first.Kind)
	}

	// Last statement should be ExportAssignment (export default)
	last := stmts.Nodes[len(stmts.Nodes)-1]
	if last.Kind != ast.KindExportAssignment {
		t.Errorf("last statement kind = %s, want ExportAssignment", last.Kind)
	}
}

// TestNixTSBlockSingleLine verifies that /* @ts: */ block comments produce top-level declarations.
func TestNixTSBlockSingleLine(t *testing.T) {
	t.Parallel()
	const nixSrc = `/* @ts: export type Bar = number; */
{ lib }: lib`
	opts := ast.SourceFileParseOptions{FileName: "/tsline.nix", Path: "/tsline.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	stmts := sf.Statements
	if len(stmts.Nodes) < 2 {
		t.Fatalf("expected at least 2 statements, got %d", len(stmts.Nodes))
	}

	first := stmts.Nodes[0]
	if first.Kind != ast.KindTypeAliasDeclaration {
		t.Errorf("first statement kind = %s, want TypeAliasDeclaration", first.Kind)
	}
}

// TestNixTSBlockIntellisense verifies that GetTouchingToken finds tokens inside @ts blocks.
func TestNixTSBlockIntellisense(t *testing.T) {
	t.Parallel()
	const nixSrc = `/* @ts:
export type Foo = string;
*/
{ lib }: lib`
	opts := ast.SourceFileParseOptions{FileName: "/tsintelli.nix", Path: "/tsintelli.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	// Position of "Foo" inside the @ts block
	fooOffset := strings.Index(nixSrc, "Foo")
	if fooOffset < 0 {
		t.Fatal("could not find 'Foo' in source")
	}
	token := astnav.GetTouchingToken(sf, fooOffset)
	if token == nil {
		t.Fatalf("GetTouchingToken(%d) returned nil for 'Foo'", fooOffset)
	}
	if token.Kind != ast.KindIdentifier {
		t.Errorf("GetTouchingToken(%d) for 'Foo' returned %s, want Identifier", fooOffset, token.Kind)
	}

	// Position of "string" keyword
	stringOffset := strings.Index(nixSrc, "string")
	if stringOffset < 0 {
		t.Fatal("could not find 'string' in source")
	}
	token = astnav.GetTouchingToken(sf, stringOffset)
	if token == nil {
		t.Fatalf("GetTouchingToken(%d) returned nil for 'string'", stringOffset)
	}
	if token.Kind != ast.KindStringKeyword {
		t.Errorf("GetTouchingToken(%d) for 'string' returned %s, want StringKeyword", stringOffset, token.Kind)
	}
}


// findVarDeclType walks the AST looking for a VariableDeclaration with the given name
// and returns its type node kind.
func findVarDeclType(node *ast.Node, name string) *ast.Node {
	var result *ast.Node
	node.ForEachChild(func(child *ast.Node) bool {
		if result != nil {
			return true
		}
		if child.Kind == ast.KindVariableStatement {
			declList := child.AsVariableStatement().DeclarationList
			if declList != nil {
				for _, d := range declList.AsVariableDeclarationList().Declarations.Nodes {
					vd := d.AsVariableDeclaration()
					if vd.Name() != nil && vd.Name().Kind == ast.KindIdentifier &&
						vd.Name().AsIdentifier().Text == name && vd.Type != nil {
						result = vd.Type
						return true
					}
				}
			}
		}
		if r := findVarDeclType(child, name); r != nil {
			result = r
			return true
		}
		return false
	})
	return result
}

// findPropertyType walks the AST looking for a PropertyAssignment with the given name
// and returns its type node.
func findPropertyType(node *ast.Node, name string) *ast.Node {
	var result *ast.Node
	node.ForEachChild(func(child *ast.Node) bool {
		if result != nil {
			return true
		}
		if child.Kind == ast.KindPropertyAssignment {
			pa := child.AsPropertyAssignment()
			n := pa.Name()
			if n != nil && n.Kind == ast.KindIdentifier && n.AsIdentifier().Text == name {
				result = pa.Type
				return true
			}
		}
		if r := findPropertyType(child, name); r != nil {
			result = r
			return true
		}
		return false
	})
	return result
}

// TestTSTypeBlockInRecBinding verifies that a @ts: annotation in a rec attrset
// binding produces a FunctionType annotation on the variable declaration.
func TestTSTypeBlockInRecBinding(t *testing.T) {
	t.Parallel()
nixSrc := "rec {\n  # @ts: <A>(f: (a: A) => A) => A\n  fix = f: let x = f x; in x;\n}"
	opts := ast.SourceFileParseOptions{FileName: "/rec.nix", Path: "/rec.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	typeNode := findVarDeclType(sf.AsNode(), "fix")
	if typeNode == nil {
		t.Fatal("expected type annotation on 'fix' variable declaration, got nil")
	}
	if typeNode.Kind != ast.KindFunctionType {
		t.Errorf("type node kind = %s, want FunctionType", typeNode.Kind)
	}
}

// TestTSTypeBlockInLetBinding verifies that a @ts: annotation in a let binding
// produces a type annotation on the variable declaration.
func TestTSTypeBlockInLetBinding(t *testing.T) {
	t.Parallel()
nixSrc := "let\n  # @ts: (a: string) => number\n  myFunc = x: x;\nin myFunc"
	opts := ast.SourceFileParseOptions{FileName: "/let.nix", Path: "/let.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	typeNode := findVarDeclType(sf.AsNode(), "myFunc")
	if typeNode == nil {
		t.Fatal("expected type annotation on 'myFunc' variable declaration, got nil")
	}
	if typeNode.Kind != ast.KindFunctionType {
		t.Errorf("type node kind = %s, want FunctionType", typeNode.Kind)
	}
}

// TestTSTypeBlockPriority verifies that a @ts: annotation takes priority
// over a Haskell-style # Type annotation in the same doc comment.
func TestTSTypeBlockPriority(t *testing.T) {
	t.Parallel()
// The Haskell type would produce (a: A) => A (single type param),
	// but the # @ts: annotation takes priority with explicit string type.
	nixSrc := "let\n  # @ts: (x: string) => string\n  id = x: x;\nin id"
	opts := ast.SourceFileParseOptions{FileName: "/prio.nix", Path: "/prio.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	typeNode := findVarDeclType(sf.AsNode(), "id")
	if typeNode == nil {
		t.Fatal("expected type annotation on 'id', got nil")
	}
	if typeNode.Kind != ast.KindFunctionType {
		t.Fatalf("type node kind = %s, want FunctionType", typeNode.Kind)
	}
	// The TS block type is (x: string) => string, which should have
	// a parameter with StringKeyword type (not a TypeReference like the
	// Haskell-style 'a -> a' would produce).
	ft := typeNode.AsFunctionTypeNode()
	if len(ft.Parameters.Nodes) != 1 {
		t.Fatalf("expected 1 parameter, got %d", len(ft.Parameters.Nodes))
	}
	paramType := ft.Parameters.Nodes[0].AsParameterDeclaration().Type
	if paramType == nil {
		t.Fatal("expected parameter type, got nil")
	}
	if paramType.Kind != ast.KindStringKeyword {
		t.Errorf("parameter type kind = %s, want StringKeyword (TS block should take priority)", paramType.Kind)
	}
}

// TestTSTypeBlockInAttrset verifies that @ts: annotations in plain attrsets
// are intentionally NOT applied to property assignments (only to variable
// declarations in let/rec). TS contextual types on property assignments
// can conflict with other properties.
func TestTSTypeBlockInAttrset(t *testing.T) {
	t.Parallel()
	nixSrc := "{\n  # @ts: (a: string) => number\n  myFunc = x: x;\n}"
	opts := ast.SourceFileParseOptions{FileName: "/attr.nix", Path: "/attr.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	typeNode := findPropertyType(sf.AsNode(), "myFunc")
	if typeNode != nil {
		t.Errorf("expected NO type annotation on plain attrset property, but got %s", typeNode.Kind)
	}
}

// TestTSTypeBlockMultiLineIntersection verifies that a multi-line @ts: annotation
// with intersection/overload types (like the foldl' extends overload) parses correctly.
func TestTSTypeBlockMultiLineIntersection(t *testing.T) {
	t.Parallel()
// Simplified version of the foldl' overload type:
	// ((op: any) => (acc: any) => any) & (<A, B>(op: (a: A) => (b: B) => A) => (acc: A) => (list: B[]) => A)
	tsType := "((op: any) => (acc: any) => any) & (<A, B>(op: (a: A) => (b: B) => A) => (acc: A) => (list: B[]) => A)"
	nixSrc := "rec {\n  # @ts: " + tsType + "\n  foldl_ = op: acc: builtins.foldl' op acc;\n}"
	opts := ast.SourceFileParseOptions{FileName: "/foldl.nix", Path: "/foldl.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	typeNode := findVarDeclType(sf.AsNode(), "foldl_")
	if typeNode == nil {
		t.Fatal("expected type annotation on 'foldl_' variable declaration, got nil")
	}
	// Intersection of two function types → IntersectionType
	if typeNode.Kind != ast.KindIntersectionType {
		t.Errorf("type node kind = %s, want IntersectionType", typeNode.Kind)
	}
}

// TestTSTypeBlockFoldlExtendsOverload verifies the full foldl' extends overload type
// with mapped tuples, conditional types, and infer parses correctly.
func TestTSTypeBlockFoldlExtendsOverload(t *testing.T) {
	t.Parallel()
tsType := "((op: any) => (acc: (self: any) => {}) =>\n" +
		"  <T extends any[]>(list: [...{ [K in keyof T]: (final: any) => (prev: any) => T[K] }]) =>\n" +
		"  (self: any) => (\n" +
		"    { [K in keyof T]: (x: T[K]) => void }[number] extends (x: infer U) => void ? U : never\n" +
		"  )\n" +
		") & (\n" +
		"  <A, B>(op: (a: A) => (b: B) => A) => (acc: A) => (list: B[]) => A\n" +
		")"
	nixSrc := "rec {\n  /* @ts:\n  " + tsType + "\n  */\n  foldl_ = op: acc: builtins.foldl' op acc;\n}"
	opts := ast.SourceFileParseOptions{FileName: "/foldl2.nix", Path: "/foldl2.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	typeNode := findVarDeclType(sf.AsNode(), "foldl_")
	if typeNode == nil {
		t.Fatal("expected type annotation on 'foldl_' variable declaration, got nil")
	}
	if typeNode.Kind != ast.KindIntersectionType {
		t.Errorf("type node kind = %s, want IntersectionType", typeNode.Kind)
	}
}

// TestTSTypeBlockFixGeneric verifies that fix's @ts: annotation <A>(f: (a: A) => A) => A
// parses correctly as a FunctionType with a type parameter.
func TestTSTypeBlockFixGeneric(t *testing.T) {
	t.Parallel()
nixSrc := "rec {\n  # @ts: <A>(f: (a: A) => A) => A\n  fix = f: let x = f x; in x;\n}"
	opts := ast.SourceFileParseOptions{FileName: "/fix.nix", Path: "/fix.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	typeNode := findVarDeclType(sf.AsNode(), "fix")
	if typeNode == nil {
		t.Fatal("expected type annotation on 'fix' variable declaration, got nil")
	}
	if typeNode.Kind != ast.KindFunctionType {
		t.Errorf("type node kind = %s, want FunctionType", typeNode.Kind)
	}
	// Verify it has a type parameter
	ft := typeNode.AsFunctionTypeNode()
	if ft.TypeParameters == nil || len(ft.TypeParameters.Nodes) == 0 {
		t.Error("expected type parameter <A> on fix's function type")
	}
}

// TestImportPathClickThrough verifies that GetTouchingToken at the path position
// in `import ./foo.nix` finds the StringLiteral for the path.
// The path expression emits: "./foo.nix" as string & { readonly __import: typeof import("./foo.nix")["default"] }
// So the token should be a StringLiteral inside an AsExpression.
func TestImportPathClickThrough(t *testing.T) {
	t.Parallel()
	//                    0         1         2
	//                    0123456789012345678901234567
	const nixSrc = `import ./foo.nix`
	opts := ast.SourceFileParseOptions{FileName: "/import.nix", Path: "/import.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	// Find the position of "./foo.nix" in the source
	pathOffset := strings.Index(nixSrc, "./foo.nix")
	if pathOffset < 0 {
		t.Fatal("could not find './foo.nix' in source")
	}

	token := astnav.GetTouchingToken(sf, pathOffset)
	if token == nil {
		t.Fatalf("GetTouchingToken(%d) returned nil for './foo.nix'", pathOffset)
	}
	if token.Kind != ast.KindStringLiteral {
		t.Fatalf("GetTouchingToken(%d) returned %s, want StringLiteral", pathOffset, token.Kind)
	}
	if token.Text() != "./foo.nix" {
		t.Errorf("token text = %q, want %q", token.Text(), "./foo.nix")
	}

	// The string should be inside an AsExpression (the phantom type assertion)
	parent := token.Parent
	if parent == nil {
		t.Fatal("string literal has no parent")
	}
	if parent.Kind != ast.KindAsExpression {
		t.Errorf("parent kind = %s, want AsExpression", parent.Kind)
	}
}

// TestImportKeywordClickThrough verifies that GetTouchingToken at the `import` keyword
// in `import ./foo.nix` finds the "import" identifier (for builtins.import), not "builtins".
//
// Note: hover/go-to-definition on `import` requires builtins.d.ts to be loaded
// by the program so that `builtins.import` resolves. This test only verifies AST
// navigation; builtins resolution is tested at the program level.
func TestImportKeywordClickThrough(t *testing.T) {
	t.Parallel()
	const nixSrc = `import ./foo.nix`
	opts := ast.SourceFileParseOptions{FileName: "/import2.nix", Path: "/import2.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	// Test both GetTouchingToken and GetTouchingPropertyName (used by definition handler)
	for _, method := range []struct {
		name string
		fn   func(*ast.SourceFile, int) *ast.Node
	}{
		{"GetTouchingToken", astnav.GetTouchingToken},
		{"GetTouchingPropertyName", astnav.GetTouchingPropertyName},
	} {
		t.Run(method.name, func(t *testing.T) {
			token := method.fn(sf, 0)
			if token == nil {
				t.Fatalf("%s(0) returned nil for 'import' keyword", method.name)
			}
			if token.Kind != ast.KindIdentifier {
				t.Fatalf("%s(0) returned %s, want Identifier", method.name, token.Kind)
			}
			// Should be "import" (for builtins.import), not "builtins"
			if token.AsIdentifier().Text != "import" {
				t.Errorf("identifier text = %q, want \"import\"", token.AsIdentifier().Text)
			}
			// The "import" identifier should be the name of a PropertyAccessExpression
			// (builtins.import), so clicking it can navigate to the import property.
			if token.Parent == nil || token.Parent.Kind != ast.KindPropertyAccessExpression {
				parentKind := "nil"
				if token.Parent != nil {
					parentKind = token.Parent.Kind.String()
				}
				t.Errorf("import identifier parent = %s, want PropertyAccessExpression", parentKind)
			}
		})
	}
}

// TestImportKeywordHoverResolution verifies that the checker resolves the "import"
// identifier in `builtins.import(...)` to the import property on the Builtins interface
// when builtins.d.ts is loaded.
func TestImportKeywordHoverResolution(t *testing.T) {
	t.Parallel()

	builtinsDts := `
interface Builtins {
  import(path: string): any;
  throw(s: string): never;
}
declare const builtins: Builtins;
`
	nixSrc := `import ./foo.nix`
	fooSrc := `42`

	fs := vfstest.FromMap(map[string]string{
		"/test.nix":        nixSrc,
		"/foo.nix":         fooSrc,
		"/builtins.d.ts":   builtinsDts,
		"/tsconfig.json": `{
			"compilerOptions": { "noLib": true, "moduleResolution": "bundler", "allowArbitraryExtensions": true },
			"files": ["builtins.d.ts", "test.nix"]
		}`,
	}, false)
	fs = bundled.WrapFS(fs)

	host := compiler.NewCompilerHost("/", fs, bundled.LibPath(), nil, nil)
	parsed, errs := tsoptions.GetParsedCommandLineOfConfigFile("/tsconfig.json", &core.CompilerOptions{}, nil, host, nil)
	if len(errs) > 0 {
		t.Fatalf("config parse errors: %v", errs)
	}

	p := compiler.NewProgram(compiler.ProgramOptions{Config: parsed, Host: host})
	p.BindSourceFiles()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find the "import" identifier at position 0
	node := astnav.GetTouchingPropertyName(file, 0)
	if node == nil || node.Kind != ast.KindIdentifier {
		kind := "nil"
		if node != nil {
			kind = node.Kind.String()
		}
		t.Fatalf("GetTouchingPropertyName(0) = %s, want Identifier", kind)
	}
	if node.AsIdentifier().Text != "import" {
		t.Fatalf("identifier text = %q, want \"import\"", node.AsIdentifier().Text)
	}

	// The checker should resolve this to the "import" property on Builtins
	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("GetSymbolAtLocation returned nil for 'import' identifier; builtins.import is not resolvable")
	}
	if sym.Name != "import" {
		t.Errorf("symbol name = %q, want \"import\"", sym.Name)
	}
}

// TestLetBindingHover verifies that hovering over a variable reference in a let
// expression resolves to the let-bound symbol with a proper type.
func TestLetBindingHover(t *testing.T) {
	t.Parallel()

	builtinsDts := `
declare const builtins: any;
`
	nixSrc := `let x = 42; in x`

	fs := vfstest.FromMap(map[string]string{
		"/test.nix":      nixSrc,
		"/builtins.d.ts": builtinsDts,
		"/tsconfig.json": `{
			"compilerOptions": { "noLib": true, "moduleResolution": "bundler", "allowArbitraryExtensions": true },
			"files": ["builtins.d.ts", "test.nix"]
		}`,
	}, false)
	fs = bundled.WrapFS(fs)

	host := compiler.NewCompilerHost("/", fs, bundled.LibPath(), nil, nil)
	parsed, errs := tsoptions.GetParsedCommandLineOfConfigFile("/tsconfig.json", &core.CompilerOptions{}, nil, host, nil)
	if len(errs) > 0 {
		t.Fatalf("config parse errors: %v", errs)
	}

	p := compiler.NewProgram(compiler.ProgramOptions{Config: parsed, Host: host})
	p.BindSourceFiles()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find the "x" reference in the body (the second "x", at the `in x` part)
	xRefOffset := strings.LastIndex(nixSrc, "x")
	if xRefOffset < 0 {
		t.Fatal("could not find 'x' reference in source")
	}

	node := astnav.GetTouchingPropertyName(file, xRefOffset)
	if node == nil || node.Kind != ast.KindIdentifier {
		kind := "nil"
		if node != nil {
			kind = node.Kind.String()
		}
		t.Fatalf("GetTouchingPropertyName(%d) = %s, want Identifier", xRefOffset, kind)
	}
	if node.AsIdentifier().Text != "x" {
		t.Fatalf("identifier text = %q, want \"x\"", node.AsIdentifier().Text)
	}

	// The checker should resolve this to the let-bound "x" symbol
	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("GetSymbolAtLocation returned nil for 'x'; let binding not resolvable")
	}
	if sym.Name != "x" {
		t.Errorf("symbol name = %q, want \"x\"", sym.Name)
	}

	// Verify the type is number (from the literal 42)
	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("GetTypeOfSymbolAtLocation returned nil")
	}
	typeStr := c.TypeToString(tp)
	if typeStr != "42" && typeStr != "number" {
		t.Errorf("type of x = %q, want \"42\" or \"number\"", typeStr)
	}
}

// TestLetBindingInFunctionBodyHover verifies that hovering over a variable
// defined in a let expression inside a function body resolves correctly.
// This is the pattern used by stage.nix: `{ lib, ... }: let x = ...; in x`.
func TestLetBindingInFunctionBodyHover(t *testing.T) {
	t.Parallel()

	builtinsDts := `
declare const builtins: any;
`
	nixSrc := `{ lib }: let x = 42; in x`

	fs := vfstest.FromMap(map[string]string{
		"/test.nix":      nixSrc,
		"/builtins.d.ts": builtinsDts,
		"/tsconfig.json": `{
			"compilerOptions": { "noLib": true, "moduleResolution": "bundler", "allowArbitraryExtensions": true },
			"files": ["builtins.d.ts", "test.nix"]
		}`,
	}, false)
	fs = bundled.WrapFS(fs)

	host := compiler.NewCompilerHost("/", fs, bundled.LibPath(), nil, nil)
	parsed, errs := tsoptions.GetParsedCommandLineOfConfigFile("/tsconfig.json", &core.CompilerOptions{}, nil, host, nil)
	if len(errs) > 0 {
		t.Fatalf("config parse errors: %v", errs)
	}

	p := compiler.NewProgram(compiler.ProgramOptions{Config: parsed, Host: host})
	p.BindSourceFiles()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find the "x" reference in the body (the last "x", at `in x`)
	xRefOffset := strings.LastIndex(nixSrc, "x")
	if xRefOffset < 0 {
		t.Fatal("could not find 'x' reference in source")
	}

	node := astnav.GetTouchingPropertyName(file, xRefOffset)
	if node == nil || node.Kind != ast.KindIdentifier {
		kind := "nil"
		if node != nil {
			kind = node.Kind.String()
		}
		t.Fatalf("GetTouchingPropertyName(%d) = %s, want Identifier", xRefOffset, kind)
	}
	if node.AsIdentifier().Text != "x" {
		t.Fatalf("identifier text = %q, want \"x\"", node.AsIdentifier().Text)
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("GetSymbolAtLocation returned nil for 'x'; let binding in function body not resolvable")
	}
	if sym.Name != "x" {
		t.Errorf("symbol name = %q, want \"x\"", sym.Name)
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("GetTypeOfSymbolAtLocation returned nil")
	}
	typeStr := c.TypeToString(tp)
	if typeStr != "42" && typeStr != "number" {
		t.Errorf("type of x = %q, want \"42\" or \"number\"", typeStr)
	}
}

// TestLetBindingHoverInBody verifies that hovering over a let-bound variable
// used later in the same let block resolves correctly (e.g. `let x = 1; y = x; in y`).
func TestLetBindingHoverInBody(t *testing.T) {
	t.Parallel()

	builtinsDts := `
declare const builtins: any;
`
	// Pattern from stage.nix: function body is a let with multiple bindings
	// that reference each other and are used in the body.
	nixSrc := `{ lib }:
let
  x = 42;
  y = x;
in
  y`

	fs := vfstest.FromMap(map[string]string{
		"/test.nix":      nixSrc,
		"/builtins.d.ts": builtinsDts,
		"/tsconfig.json": `{
			"compilerOptions": { "noLib": true, "moduleResolution": "bundler", "allowArbitraryExtensions": true },
			"files": ["builtins.d.ts", "test.nix"]
		}`,
	}, false)
	fs = bundled.WrapFS(fs)

	host := compiler.NewCompilerHost("/", fs, bundled.LibPath(), nil, nil)
	parsed, errs := tsoptions.GetParsedCommandLineOfConfigFile("/tsconfig.json", &core.CompilerOptions{}, nil, host, nil)
	if len(errs) > 0 {
		t.Fatalf("config parse errors: %v", errs)
	}

	p := compiler.NewProgram(compiler.ProgramOptions{Config: parsed, Host: host})
	p.BindSourceFiles()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Test hover on each identifier
	for _, tc := range []struct {
		name   string
		target string // the identifier to find (last occurrence)
		want   string // expected symbol name
	}{
		{"y in body", "y", "y"},
		{"x in binding", "x", "x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offset := strings.LastIndex(nixSrc, tc.target)
			if offset < 0 {
				t.Fatalf("could not find %q in source", tc.target)
			}

			node := astnav.GetTouchingPropertyName(file, offset)
			if node == nil || node.Kind != ast.KindIdentifier {
				kind := "nil"
				if node != nil {
					kind = node.Kind.String()
				}
				t.Fatalf("GetTouchingPropertyName(%d) = %s, want Identifier", offset, kind)
			}

			sym := c.GetSymbolAtLocation(node)
			if sym == nil {
				t.Fatalf("GetSymbolAtLocation returned nil for %q; not resolvable on hover", tc.target)
			}
			if sym.Name != tc.want {
				t.Errorf("symbol name = %q, want %q", sym.Name, tc.want)
			}
		})
	}
}

// TestNixPathClickThrough verifies that a .nix path expression (e.g. ./foo.nix)
// is registered in the source file's Imports() list, enabling go-to-definition
// to navigate to the target file when the user clicks the path.
// TestNixPathClickThrough verifies that a .nix path expression (e.g. ./foo.nix)
// is navigable: GetTouchingToken finds the StringLiteral at the path position,
// and the phantom __import brand carries the module type for type-checking.
func TestNixPathClickThrough(t *testing.T) {
	t.Parallel()

	nixSrc := `{ lib }:
let
  path = ./foo.nix;
in
  builtins.import path`

	fs := vfstest.FromMap(map[string]string{
		"/test.nix":      nixSrc,
		"/foo.nix":       `{ x = 1; }`,
		"/builtins.d.ts": `declare const builtins: any;`,
		"/tsconfig.json": `{
			"compilerOptions": { "noLib": true, "moduleResolution": "bundler", "allowArbitraryExtensions": true },
			"files": ["builtins.d.ts", "test.nix", "foo.nix"]
		}`,
	}, false)
	fs = bundled.WrapFS(fs)

	host := compiler.NewCompilerHost("/", fs, bundled.LibPath(), nil, nil)
	parsed, errs := tsoptions.GetParsedCommandLineOfConfigFile("/tsconfig.json", &core.CompilerOptions{}, nil, host, nil)
	if len(errs) > 0 {
		t.Fatalf("config parse errors: %v", errs)
	}

	p := compiler.NewProgram(compiler.ProgramOptions{Config: parsed, Host: host})
	p.BindSourceFiles()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	// Verify the path string literal is at the right source position
	// and can be found by GetTouchingToken.
	pathOffset := strings.Index(nixSrc, "./foo.nix")
	if pathOffset < 0 {
		t.Fatal("could not find './foo.nix' in source")
	}
	token := astnav.GetTouchingToken(file, pathOffset)
	if token == nil {
		t.Fatalf("GetTouchingToken(%d) returned nil", pathOffset)
	}
	if token.Kind != ast.KindStringLiteral {
		t.Fatalf("GetTouchingToken(%d) = %s, want StringLiteral", pathOffset, token.Kind)
	}
	if token.Text() != "./foo.nix" {
		t.Errorf("token text = %q, want \"./foo.nix\"", token.Text())
	}

	// The string literal should be inside an AsExpression (the phantom type brand).
	parent := token.Parent
	if parent == nil {
		t.Fatal("string literal has no parent")
	}
	if parent.Kind != ast.KindAsExpression {
		t.Errorf("parent kind = %s, want AsExpression (phantom type brand)", parent.Kind)
	}
}

// nixProgramForHover creates a program for hover tests with builtins.d.ts.
func nixProgramForHover(t *testing.T, files map[string]string) *compiler.Program {
	t.Helper()
	if _, ok := files["/builtins.d.ts"]; !ok {
		files["/builtins.d.ts"] = readBuiltinsDTS(t)
	}
	var fileList []string
	for name := range files {
		if strings.HasSuffix(name, ".nix") || strings.HasSuffix(name, ".d.ts") {
			fileList = append(fileList, name[1:])
		}
	}
	files["/tsconfig.json"] = `{
		"compilerOptions": { "noLib": true, "moduleResolution": "bundler", "allowArbitraryExtensions": true },
		"files": ["` + strings.Join(fileList, `", "`) + `"]
	}`
	fs := vfstest.FromMap(files, false)
	fs = bundled.WrapFS(fs)
	host := compiler.NewCompilerHost("/", fs, bundled.LibPath(), nil, nil)
	parsed, errs := tsoptions.GetParsedCommandLineOfConfigFile("/tsconfig.json", &core.CompilerOptions{}, nil, host, nil)
	if len(errs) > 0 {
		t.Fatalf("config parse errors: %v", errs)
	}
	p := compiler.NewProgram(compiler.ProgramOptions{Config: parsed, Host: host})
	p.BindSourceFiles()
	return p
}

// TestCallLibsLetBodyHover reproduces the lib/default.nix pattern where hover
// works on let bindings but NOT on identifiers after `in` in the let body.
// Pattern: `let callLibs = ...; in { trivial = callLibs ./trivial.nix; }`
func TestCallLibsLetBodyHover(t *testing.T) {
	t.Parallel()

	// Exact pattern from lib/default.nix: function with let, attrset body after `in`.
	nixSrc := `lib: let
  callLibs = file: import file { lib = lib; };
in
{
  trivial = callLibs ./trivial.nix;
}`
	p := nixProgramForHover(t, map[string]string{
		"/test.nix":    nixSrc,
		"/trivial.nix": `{ lib }: { id = x: x; }`,
	})

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Test hover on identifiers both BEFORE and AFTER the `in` keyword.
	tests := []struct {
		name   string
		search string // unique substring to find the target position
		want   string // expected identifier text
	}{
		// Before `in`: this works
		{"callLibs_def", "callLibs = file", "callLibs"},
		// After `in`: these are the ones that break
		{"trivial", "trivial =", "trivial"},
		{"callLibs_use", "callLibs ./trivial", "callLibs"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			offset := strings.Index(nixSrc, tt.search)
			if offset < 0 {
				t.Fatalf("could not find %q in source", tt.search)
			}

			node := astnav.GetTouchingPropertyName(file, offset)
			if node == nil {
				t.Fatalf("GetTouchingPropertyName(%d) returned nil", offset)
			}
			t.Logf("%s: kind=%s text=%q pos=%d-%d", tt.name, node.Kind, node.Text(), node.Pos(), node.End())

			if node.Kind != ast.KindIdentifier {
				t.Fatalf("expected Identifier, got %s", node.Kind)
			}
			if node.Text() != tt.want {
				t.Fatalf("expected text %q, got %q", tt.want, node.Text())
			}

			sym := c.GetSymbolAtLocation(node)
			if sym == nil {
				t.Fatalf("GetSymbolAtLocation returned nil for %q; hover shows nothing", tt.want)
			}
			t.Logf("%s: symbol=%q flags=%v", tt.name, sym.Name, sym.Flags)

			tp := c.GetTypeOfSymbolAtLocation(sym, node)
			if tp == nil {
				t.Fatalf("GetTypeOfSymbolAtLocation returned nil for %q", tt.want)
			}
			t.Logf("%s: type=%q", tt.name, c.TypeToString(tp))
		})
	}
}

// TestCallLibsNestedLetBodyHover reproduces the exact lib/default.nix structure:
// nested let + makeExtensible + function + inner let with callLibs.
func TestCallLibsNestedLetBodyHover(t *testing.T) {
	t.Parallel()

	nixSrc := `let
  makeExtensible' =
    rattrs:
    let
      self = rattrs self;
    in
    self;

  lib = makeExtensible' (
    self:
    let
      callLibs = file: import file { lib = self; };
    in
    {

      # often used, or depending on very little
      trivial = callLibs ./trivial.nix;
      fixedPoints = callLibs ./fixed-points.nix;
    }
  );
in
lib`
	p := nixProgramForHover(t, map[string]string{
		"/test.nix":          nixSrc,
		"/trivial.nix":       `{ lib }: { id = x: x; }`,
		"/fixed-points.nix":  `{ lib }: { fix = f: let x = f x; in x; }`,
	})

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	tests := []struct {
		name   string
		search string
		want   string
	}{
		// In the let binding — should work
		{"callLibs_def", "callLibs = file", "callLibs"},
		// After the `in` — these are the reported failures
		{"trivial", "trivial = callLibs", "trivial"},
		{"callLibs_use", "callLibs ./trivial", "callLibs"},
		{"fixedPoints", "fixedPoints = callLibs", "fixedPoints"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			offset := strings.Index(nixSrc, tt.search)
			if offset < 0 {
				t.Fatalf("could not find %q in source", tt.search)
			}

			node := astnav.GetTouchingPropertyName(file, offset)
			if node == nil {
				t.Fatalf("GetTouchingPropertyName(%d) returned nil", offset)
			}
			t.Logf("%s: kind=%s text=%q pos=%d-%d", tt.name, node.Kind, node.Text(), node.Pos(), node.End())

			if node.Kind == ast.KindSourceFile {
				t.Fatalf("got SourceFile instead of token — AST walk can't reach position %d", offset)
			}

			if node.Kind != ast.KindIdentifier {
				t.Fatalf("expected Identifier, got %s", node.Kind)
			}
			if node.Text() != tt.want {
				t.Fatalf("expected text %q, got %q", tt.want, node.Text())
			}

			sym := c.GetSymbolAtLocation(node)
			if sym == nil {
				t.Fatalf("GetSymbolAtLocation returned nil for %q; hover shows nothing", tt.want)
			}
			t.Logf("%s: symbol=%q flags=%v", tt.name, sym.Name, sym.Flags)

			tp := c.GetTypeOfSymbolAtLocation(sym, node)
			if tp == nil {
				t.Fatalf("GetTypeOfSymbolAtLocation returned nil for %q", tt.want)
			}
			t.Logf("%s: type=%q", tt.name, c.TypeToString(tp))
		})
	}
}

// TestTSTypeBlockExtendsIntersection verifies that extends' @ts: annotation
// preserves overlay type via intersection.
func TestTSTypeBlockExtendsIntersection(t *testing.T) {
	t.Parallel()
nixSrc := "rec {\n  # @ts: <Ext>(overlay: (final: any) => (prev: any) => Ext) => <Base>(f: (self: any) => Base) => (self: any) => Base & Ext\n  extends_ = overlay: f: final: let prev = f final; in prev // overlay final prev;\n}"
	opts := ast.SourceFileParseOptions{FileName: "/extends.nix", Path: "/extends.nix"}
	sf := nixparser.ParseNixSourceFile(opts, nixSrc)

	typeNode := findVarDeclType(sf.AsNode(), "extends_")
	if typeNode == nil {
		t.Fatal("expected type annotation on 'extends_' variable declaration, got nil")
	}
	if typeNode.Kind != ast.KindFunctionType {
		t.Errorf("type node kind = %s, want FunctionType", typeNode.Kind)
	}
}

// TestNixPathHover verifies that hovering over a .nix path shows the module type
// when resolvable, and just the string type when not.
func TestNixPathHover(t *testing.T) {
	t.Parallel()

	p := nixProgramForHover(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
`,
		"/foo.nix": `{ x = 1; y = "hello"; }`,
		"/test.nix": `let
  resolved = ./foo.nix;
  unresolved = ./nonexistent.nix;
in
  { inherit resolved unresolved; }`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	nixSrc := file.Text()

	// Test resolved path: ./foo.nix should carry __import brand with module type
	t.Run("resolved", func(t *testing.T) {
		idx := strings.Index(nixSrc, "resolved =") 
		node := astnav.GetTouchingPropertyName(file, idx)
		if node == nil {
			t.Fatal("node not found")
		}
		sym := c.GetSymbolAtLocation(node)
		if sym == nil {
			t.Fatal("symbol not found")
		}
		tp := c.GetTypeOfSymbolAtLocation(sym, node)
		if tp == nil {
			t.Fatal("type not found")
		}
		typeStr := c.TypeToString(tp)
		t.Logf("resolved path type: %s", typeStr)
		// Should contain the module type via __import brand
		if !strings.Contains(typeStr, "x") || !strings.Contains(typeStr, "number") {
			t.Errorf("expected module type with x: number, got %q", typeStr)
		}
	})

	// Test unresolved path: ./nonexistent.nix should degrade to string
	t.Run("unresolved", func(t *testing.T) {
		idx := strings.Index(nixSrc, "unresolved =")
		node := astnav.GetTouchingPropertyName(file, idx)
		if node == nil {
			t.Fatal("node not found")
		}
		sym := c.GetSymbolAtLocation(node)
		if sym == nil {
			t.Fatal("symbol not found")
		}
		tp := c.GetTypeOfSymbolAtLocation(sym, node)
		if tp == nil {
			t.Fatal("type not found")
		}
		typeStr := c.TypeToString(tp)
		t.Logf("unresolved path type: %s", typeStr)
		// Should be string (or string & { __import: any }) — not an error
		if !strings.Contains(typeStr, "string") {
			t.Errorf("expected string type for unresolved path, got %q", typeStr)
		}
	})
}

