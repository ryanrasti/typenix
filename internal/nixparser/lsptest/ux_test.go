package lsptest

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

func makeProgram(t *testing.T, files map[string]string) *compiler.Program {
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

// TestInheritFromSourceHover verifies that hovering over the source expression
// in `inherit (x) y` resolves to x's definition and shows its type.
func TestInheritFromSourceHover(t *testing.T) {
	t.Parallel()

	nixSrc := `let
  x = { foo = 1; bar = 2; };
in
{
  inherit (x) foo;
}`

	p := makeProgram(t, map[string]string{"/test.nix": nixSrc})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find "x" in "inherit (x) foo" — it's the last "x" before "foo"
	inheritLine := "inherit (x) foo"
	inheritIdx := strings.Index(nixSrc, inheritLine)
	if inheritIdx < 0 {
		t.Fatal("could not find inherit line")
	}
	xIdx := inheritIdx + strings.Index(inheritLine, "x")

	node := astnav.GetTouchingPropertyName(file, xIdx)
	if node == nil {
		t.Fatal("GetTouchingPropertyName returned nil for inherit source 'x'")
	}
	t.Logf("node kind=%s", node.Kind)

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Errorf("GetSymbolAtLocation returned nil for inherit source 'x' — hover would show nothing")
	} else {
		tp := c.GetTypeOfSymbolAtLocation(sym, node)
		if tp == nil {
			t.Errorf("type is nil for inherit source 'x'")
		} else {
			typeStr := c.TypeToString(tp)
			t.Logf("type of inherit source x = %s", typeStr)
			if typeStr == "any" || typeStr == "" {
				t.Errorf("type of inherit source x = %q, expected object type", typeStr)
			}
		}
	}
}

// TestInheritNameGoToDefinition verifies that hovering over an inherited name
// in `inherit (x) foo` resolves to foo's definition within x.
func TestInheritNameGoToDefinition(t *testing.T) {
	t.Parallel()

	nixSrc := `let
  x = { foo = 42; bar = 2; };
in
{
  inherit (x) foo;
}`

	p := makeProgram(t, map[string]string{"/test.nix": nixSrc})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find "foo" in "inherit (x) foo"
	inheritLine := "inherit (x) foo"
	inheritIdx := strings.Index(nixSrc, inheritLine)
	if inheritIdx < 0 {
		t.Fatal("could not find inherit line")
	}
	fooIdx := inheritIdx + strings.Index(inheritLine, "foo")

	node := astnav.GetTouchingPropertyName(file, fooIdx)
	if node == nil {
		t.Fatal("GetTouchingPropertyName returned nil for inherited name 'foo'")
	}
	t.Logf("node kind=%s text=%q", node.Kind, node.Text())

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Errorf("GetSymbolAtLocation returned nil for inherited name 'foo' — go-to-definition would fail")
	} else {
		tp := c.GetTypeOfSymbolAtLocation(sym, node)
		if tp != nil {
			typeStr := c.TypeToString(tp)
			t.Logf("type of inherited foo = %s", typeStr)
		}

		// Check that we can find the definition
		decls := sym.Declarations
		if len(decls) == 0 {
			t.Errorf("no declarations for inherited 'foo' — go-to-definition would fail")
		} else {
			t.Logf("declaration count = %d, first kind = %s", len(decls), decls[0].Kind)
		}
	}
}

// TestClassTransformCallsiteHover verifies that hovering over a callLibs-style
// callsite in a class-transformed attrset shows the function type, not "this".
func TestClassTransformCallsiteHover(t *testing.T) {
	t.Parallel()

	nixSrc := `let
  # @ts: <F extends string>(file: F) => F extends { readonly __import: infer M } ? M : any
  callLibs = file: import file;
  lib = self: {
    trivial = callLibs ./trivial.nix;
  };
in
  lib`

	p := makeProgram(t, map[string]string{
		"/test.nix":    nixSrc,
		"/trivial.nix": `{ x = 1; }`,
	})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find "callLibs" at the callsite (not the definition)
	callsiteIdx := strings.Index(nixSrc, "callLibs ./trivial")
	if callsiteIdx < 0 {
		t.Fatal("could not find callLibs callsite")
	}

	node := astnav.GetTouchingPropertyName(file, callsiteIdx)
	if node == nil {
		t.Fatal("GetTouchingPropertyName returned nil for callLibs callsite")
	}
	t.Logf("node kind=%s text=%q", node.Kind, node.Text())

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("GetSymbolAtLocation returned nil for callLibs callsite")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("type is nil for callLibs callsite")
	}
	typeStr := c.TypeToString(tp)
	t.Logf("type of callLibs callsite = %s", typeStr)

	// Should NOT be "this" or empty
	if typeStr == "this" || typeStr == "typeof this" {
		t.Errorf("callLibs callsite type = %q, should be the function type not 'this'", typeStr)
	}
	// Verify type display uses clean TypeScript syntax, not nix source text.
	if strings.Contains(typeStr, "= file:") || strings.Contains(typeStr, "import file") {
		t.Errorf("callLibs callsite type contains nix source text (mixed nix/TS in hover): %s", typeStr)
	}
	// Verify type parameter names are present
	if !strings.Contains(typeStr, "F") {
		t.Errorf("callLibs callsite type missing type parameter F: %s", typeStr)
	}
}

// TestClassTransformLetVarHover verifies that hovering over a let-bound variable
// (like callLibs) inside a class-transformed body shows the variable's type,
// not "this". The class transform rewrites such references to this.#callLibs,
// but the hover should resolve to the field and show the function type.
func TestClassTransformLetVarHover(t *testing.T) {
	t.Parallel()

	
	nixSrc := `let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible_ = rattrs:
    let self = rattrs self;
    in self;
  # @ts: class Lib
  lib = makeExtensible_ (self: let callLibs = file: import file; in {
    trivial = callLibs ./trivial.nix;
  });
in lib`

	p := nixProgramForHover(t, map[string]string{
		"/test.nix":    nixSrc,
		"/trivial.nix": `{ x = 1; }`,
	})

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("no source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find "callLibs" at the callsite (inside the class body)
	callsiteIdx := strings.Index(nixSrc, "callLibs ./trivial")
	if callsiteIdx < 0 {
		t.Fatal("could not find callLibs callsite")
	}

	node := astnav.GetTouchingPropertyName(file, callsiteIdx)
	if node == nil {
		t.Fatal("GetTouchingPropertyName returned nil for callLibs callsite")
	}
	nodeText := ""
	if node.Kind == ast.KindIdentifier || node.Kind == ast.KindPrivateIdentifier {
		nodeText = node.Text()
	}
	t.Logf("node kind=%s text=%q pos=%d-%d", node.Kind, nodeText, node.Pos(), node.End())

	// Should NOT find a "this" keyword — should find the field identifier
	if node.Kind == ast.KindThisKeyword {
		t.Fatal("hovering callLibs at callsite resolved to 'this' keyword, should resolve to the field")
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("GetSymbolAtLocation returned nil for callLibs in class body")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("type is nil for callLibs in class body")
	}
	typeStr := c.TypeToString(tp)
	t.Logf("callLibs in class body type = %s", typeStr)

	if typeStr == "this" || typeStr == "typeof this" || typeStr == "Lib" {
		t.Errorf("callLibs type = %q, should be the function type", typeStr)
	}
}

// TestAnnotatedBindingBodyHover verifies that hovering over identifiers inside
// the body of a type-annotated binding (like makeExtensible') shows types.
// Previously, the body was replaced with `undefined as any`, making hover on
// body contents return nothing.
func TestAnnotatedBindingBodyHover(t *testing.T) {
	t.Parallel()

	
	nixSrc := `let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible_ = rattrs:
    let self = rattrs self;
    in self;
in makeExtensible_`

	p := nixProgramForHover(t, map[string]string{
		"/test.nix": nixSrc,
	})

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("no source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Test hovering over "rattrs" in the body (the parameter used in the body)
	rattrsIdx := strings.Index(nixSrc, "rattrs self")
	if rattrsIdx < 0 {
		t.Fatal("could not find 'rattrs self' in source")
	}

	node := astnav.GetTouchingPropertyName(file, rattrsIdx)
	if node == nil {
		t.Fatal("GetTouchingPropertyName returned nil for 'rattrs' in body")
	}
	t.Logf("rattrs node kind=%s pos=%d-%d", node.Kind, node.Pos(), node.End())

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Errorf("GetSymbolAtLocation returned nil for 'rattrs' in body — hover shows nothing")
	} else {
		tp := c.GetTypeOfSymbolAtLocation(sym, node)
		if tp != nil {
			typeStr := c.TypeToString(tp)
			t.Logf("rattrs type = %s", typeStr)
		}
	}

	// Test hovering over "self" in the body
	selfIdx := strings.Index(nixSrc, "in self;")
	if selfIdx < 0 {
		t.Fatal("could not find 'in self;' in source")
	}
	selfIdx += len("in ")

	selfNode := astnav.GetTouchingPropertyName(file, selfIdx)
	if selfNode == nil {
		t.Fatal("GetTouchingPropertyName returned nil for 'self' in body")
	}

	selfSym := c.GetSymbolAtLocation(selfNode)
	if selfSym == nil {
		t.Errorf("GetSymbolAtLocation returned nil for 'self' in body — hover shows nothing")
	} else {
		tp := c.GetTypeOfSymbolAtLocation(selfSym, selfNode)
		if tp != nil {
			typeStr := c.TypeToString(tp)
			t.Logf("self type = %s", typeStr)
		}
	}
}

// TestAnnotatedBindingDefinitionHover verifies that hovering over the definition
// name of a type-annotated binding shows the type signature, not the full body.
func TestAnnotatedBindingDefinitionHover(t *testing.T) {
	t.Parallel()

	
	nixSrc := `let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible_ = rattrs:
    let self = rattrs self;
    in self;
in makeExtensible_`

	p := nixProgramForHover(t, map[string]string{
		"/test.nix": nixSrc,
	})

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("no source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Hover over the definition "makeExtensible_"
	defIdx := strings.Index(nixSrc, "makeExtensible_ = rattrs")
	if defIdx < 0 {
		t.Fatal("could not find definition")
	}

	node := astnav.GetTouchingPropertyName(file, defIdx)
	if node == nil {
		t.Fatal("GetTouchingPropertyName returned nil")
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("GetSymbolAtLocation returned nil for makeExtensible_ definition")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("type is nil for makeExtensible_ definition")
	}

	typeStr := c.TypeToString(tp)
	t.Logf("makeExtensible_ definition type = %s", typeStr)

	// Should show the annotated type, not the full body
	if strings.Contains(typeStr, "let self") || strings.Contains(typeStr, "rattrs self") {
		t.Errorf("makeExtensible_ definition hover shows body text: %s", typeStr)
	}
	// Should show the generic type from the annotation
	if !strings.Contains(typeStr, "T") || !strings.Contains(typeStr, "rattrs") {
		t.Logf("note: type may not show annotation params; got: %s", typeStr)
	}
}

// TestTypeAnnotationPreservesBody verifies that when a binding has an explicit
// type annotation via doc comment, the function body is still accessible for
// hover/go-to-definition (variables inside should not be grayed out as unused).
func TestTypeAnnotationPreservesBody(t *testing.T) {
	t.Parallel()

	nixSrc := `{ }:
let
  inherit (builtins) length;

  /**
    # Type

    ` + "```" + `
    foo :: [a] -> Number
    ` + "```" + `
  */
  foo = xs: length xs;
in
{ inherit foo; }`

	p := makeProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
  length(list: any[]): number;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
`,
		"/test.nix": nixSrc,
	})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	_, done := p.GetTypeChecker(t.Context())
	defer done()

	// The key check: variables referenced only in the body should NOT be flagged
	// as unused. When the body was replaced with 'undefined as any', variables
	// only used in the body appeared unused/grayed out in the IDE.
	diags := p.GetSemanticDiagnostics(t.Context(), file)
	for _, d := range diags {
		// TS6133 = "'x' is declared but its value is never read"
		if d.Code() == 6133 {
			t.Errorf("TS6133 (unused variable): %v — type annotation likely replaced body", d.MessageArgs())
		}
	}
}

// TestInheritFromMultipleNamesHover verifies that hovering over individual
// inherited names in `inherit (x) a b c` resolves to the correct identifier
// and doesn't bleed into adjacent names.
func TestInheritFromMultipleNamesHover(t *testing.T) {
	t.Parallel()

	nixSrc := `let
  src = {
    foldr = f: init: list: init;
    filter = pred: list: list;
    mapAttrs = f: set: set;
  };
in {
  inherit (src) foldr filter mapAttrs;
}`

	p := makeProgram(t, map[string]string{"/test.nix": nixSrc})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	inheritLine := "inherit (src) foldr filter mapAttrs;"

	tests := []struct {
		name   string
		search string
	}{
		{"foldr", "foldr"},
		{"filter", "filter"},
		{"mapAttrs", "mapAttrs"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Find the position of this name within the inherit line
			inheritIdx := strings.Index(nixSrc, inheritLine)
			if inheritIdx < 0 {
				t.Fatal("could not find inherit line")
			}
			nameInLine := strings.Index(inheritLine, tt.search)
			pos := inheritIdx + nameInLine

			node := astnav.GetTouchingPropertyName(file, pos)
			if node == nil {
				t.Fatalf("GetTouchingPropertyName(%d) returned nil", pos)
			}

			nodeText := ""
			if node.Kind == ast.KindIdentifier {
				nodeText = node.AsIdentifier().Text
			}
			t.Logf("pos=%d node kind=%s text=%q loc=[%d,%d]",
				pos, node.Kind, nodeText, node.Pos(), node.End())

			if node.Kind != ast.KindIdentifier {
				t.Errorf("expected KindIdentifier, got %s", node.Kind)
				return
			}

			// The hover range should cover just this identifier, not adjacent ones
			nodeLen := node.End() - node.Pos()
			if nodeLen > len(tt.name)+2 {
				t.Errorf("node range [%d,%d] (len %d) is too wide for %q (len %d) — hover bleeds into adjacent names",
					node.Pos(), node.End(), nodeLen, tt.name, len(tt.name))
			}

			// Symbol should resolve to the correct name
			sym := c.GetSymbolAtLocation(node)
			if sym == nil {
				t.Errorf("GetSymbolAtLocation returned nil for %q", tt.name)
				return
			}

			t.Logf("symbol name=%q", sym.Name)
			if sym.Name != tt.name {
				t.Errorf("symbol name = %q, want %q — hover resolved to wrong identifier", sym.Name, tt.name)
			}
		})
	}
}

// TestDocTypeUsesActualParamNames verifies that Haskell-style # Type annotations
// use actual parameter names from the function definition, not generic a, b, c.
func TestDocTypeUsesActualParamNames(t *testing.T) {
	t.Parallel()

	nixSrc := `{
  /**
    # Type

    ` + "```" + `
    attrByPath :: [String] -> a -> AttrSet -> a
    ` + "```" + `
  */
  attrByPath = attrPath: default: set:
    let
      result = builtins.foldl' (acc: n: acc) set attrPath;
    in result;
}`

	p := makeProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
  foldl'<A, B>(op: (a: A) => (b: B) => A, init: A, list: B[]): A;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
`,
		"/test.nix": nixSrc,
	})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find attrByPath definition
	defIdx := strings.Index(nixSrc, "attrByPath = attrPath")
	if defIdx < 0 {
		t.Fatal("could not find attrByPath definition")
	}

	node := astnav.GetTouchingPropertyName(file, defIdx)
	if node == nil {
		t.Fatal("GetTouchingPropertyName returned nil")
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("no symbol for attrByPath")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("no type for attrByPath")
	}

	typeStr := c.TypeToString(tp)
	t.Logf("attrByPath type = %s", typeStr)

	// Should use actual param names, not generic a, b, c
	if strings.Contains(typeStr, "(a:") || strings.Contains(typeStr, "(b:") || strings.Contains(typeStr, "(c:") {
		t.Errorf("type uses generic param names (a, b, c) instead of actual names: %s", typeStr)
	}
	if !strings.Contains(typeStr, "attrPath") {
		t.Errorf("type missing param name 'attrPath': %s", typeStr)
	}
	if !strings.Contains(typeStr, "default") {
		t.Errorf("type missing param name 'default': %s", typeStr)
	}
	if !strings.Contains(typeStr, "set") {
		t.Errorf("type missing param name 'set': %s", typeStr)
	}
}

// TestClassAnnotationEmitsNamedClass verifies that @ts: class Lib
// emits a named class expression, while bare @ts: class emits anonymous.
func TestClassAnnotationEmitsNamedClass(t *testing.T) {
	t.Parallel()

	nixSrc := `let
  # @ts: class Lib
  namedLib = makeExtensible (self: {
    foo = 1;
  });

  # @ts: class
  anonLib = makeExtensible (self: {
    bar = 2;
  });
in { inherit namedLib anonLib; }`

	p := makeProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
declare function makeExtensible<T>(f: new () => T): T;
`,
		"/test.nix": nixSrc,
	})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Check namedLib — should have class name "Lib" in type
	namedIdx := strings.Index(nixSrc, "namedLib = makeExtensible")
	node := astnav.GetTouchingPropertyName(file, namedIdx)
	if node == nil {
		t.Fatal("no node for namedLib")
	}
	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("no symbol for namedLib")
	}
	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	namedType := c.TypeToString(tp)
	t.Logf("namedLib type = %s", namedType)
	if !strings.Contains(namedType, "Lib") {
		t.Errorf("namedLib type should contain 'Lib' but got: %s", namedType)
	}

	// Check anonLib — should NOT have a named class
	anonIdx := strings.Index(nixSrc, "anonLib = makeExtensible")
	node2 := astnav.GetTouchingPropertyName(file, anonIdx)
	if node2 == nil {
		t.Fatal("no node for anonLib")
	}
	sym2 := c.GetSymbolAtLocation(node2)
	if sym2 == nil {
		t.Fatal("no symbol for anonLib")
	}
	tp2 := c.GetTypeOfSymbolAtLocation(sym2, node2)
	anonType := c.TypeToString(tp2)
	t.Logf("anonLib type = %s", anonType)
	// Anonymous class type typically shows as the structural type, not "Lib"
	if strings.Contains(anonType, "Lib") {
		t.Errorf("anonLib type should NOT contain 'Lib' but got: %s", anonType)
	}
}

// TestAtPatternDefinitionHover verifies that hovering over the @-pattern binding
// (e.g. `attrs` in `{ pname, version, ... }@attrs:`) shows a structured type
// with the formal parameter names, not just `any`.
func TestAtPatternDefinitionHover(t *testing.T) {
	t.Parallel()

	nixSrc := `{ pname, version, src ? null, ... }@attrs: { inherit pname version; }`

	p := makeProgram(t, map[string]string{"/test.nix": nixSrc})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find the `attrs` identifier at the @-pattern definition
	attrIdx := strings.Index(nixSrc, "attrs:")
	if attrIdx < 0 {
		t.Fatal("could not find 'attrs' in source")
	}

	node := astnav.GetTouchingToken(file, attrIdx)
	if node == nil {
		t.Fatal("no node at attrs definition")
	}
	t.Logf("node kind=%s", node.Kind)

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("no symbol for attrs")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("no type for attrs")
	}
	typeStr := c.TypeToString(tp)
	t.Logf("type of attrs: %s", typeStr)

	// The type should include the formal parameter names, not just `any`
	if typeStr == "any" {
		t.Errorf("attrs type should be structured, not 'any'")
	}
	if !strings.Contains(typeStr, "pname") {
		t.Errorf("attrs type should contain 'pname', got: %s", typeStr)
	}
	if !strings.Contains(typeStr, "version") {
		t.Errorf("attrs type should contain 'version', got: %s", typeStr)
	}
}

// TestAtPatternWithTypeAnnotations verifies that # @ts: annotations on formals
// flow through to the @-pattern binding type.
func TestAtPatternWithTypeAnnotations(t *testing.T) {
	t.Parallel()

	nixSrc := `{
  # @ts: string
  pname,
  # @ts: string
  version,
  # @ts: any[]
  buildInputs ? [],
  # @ts: boolean
  doCheck ? false,
  ...
}@attrs: attrs`

	p := makeProgram(t, map[string]string{"/test.nix": nixSrc})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Hover over `attrs` in the body (the return value)
	bodyIdx := strings.LastIndex(nixSrc, "attrs")
	node := astnav.GetTouchingToken(file, bodyIdx)
	if node == nil {
		t.Fatal("no node at attrs reference")
	}
	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("no symbol for attrs")
	}
	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	typeStr := c.TypeToString(tp)
	t.Logf("type of attrs: %s", typeStr)

	// Check that typed formals show their types
	if !strings.Contains(typeStr, "pname: string") {
		t.Errorf("expected pname: string in %q", typeStr)
	}
	if !strings.Contains(typeStr, "version: string") {
		t.Errorf("expected version: string in %q", typeStr)
	}
	if !strings.Contains(typeStr, "buildInputs: any[]") {
		t.Errorf("expected buildInputs: any[] in %q", typeStr)
	}
	if !strings.Contains(typeStr, "doCheck") || !strings.Contains(typeStr, "boolean") {
		t.Errorf("expected doCheck: boolean in %q", typeStr)
	}
}

// TestFormalsTypeAnnotationArray verifies that # @ts: any[] on a plain formal
// (no @ pattern) resolves correctly in the checker.
func TestFormalsTypeAnnotationArray(t *testing.T) {
	t.Parallel()

	nixSrc := `{
  # @ts: any[]
  buildInputs ? [],
  ...
}: buildInputs`

	p := makeProgram(t, map[string]string{"/test.nix": nixSrc})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Hover over `buildInputs` in the body
	idx := strings.LastIndex(nixSrc, "buildInputs")
	node := astnav.GetTouchingToken(file, idx)
	if node == nil {
		t.Fatal("no token")
	}
	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("no symbol")
	}
	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	typeStr := c.TypeToString(tp)
	t.Logf("type of buildInputs: %s", typeStr)
	if !strings.Contains(typeStr, "any[]") {
		t.Errorf("expected type containing any[], got %s", typeStr)
	}
}

// TestAtPatternBodyReference verifies that using the @-pattern variable
// inside the function body works and shows the structured type.
func TestAtPatternBodyReference(t *testing.T) {
	t.Parallel()

	nixSrc := `{ pname, version, ... }@attrs: attrs.pname`

	p := makeProgram(t, map[string]string{"/test.nix": nixSrc})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Find `attrs.pname` — hover over `attrs` in the body
	bodyIdx := strings.LastIndex(nixSrc, "attrs")
	node := astnav.GetTouchingPropertyName(file, bodyIdx)
	if node == nil {
		t.Fatal("no node at attrs body reference")
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("no symbol for attrs in body")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	typeStr := c.TypeToString(tp)
	t.Logf("type of attrs in body: %s", typeStr)

	if typeStr == "any" {
		t.Errorf("attrs type in body should be structured, not 'any'")
	}
	if !strings.Contains(typeStr, "pname") {
		t.Errorf("attrs type should contain 'pname', got: %s", typeStr)
	}
}
