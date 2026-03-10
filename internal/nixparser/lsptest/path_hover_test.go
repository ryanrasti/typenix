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
	"github.com/microsoft/typescript-go/internal/tspath"
	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

// TestNixDirectoryPathHover verifies that hovering over a directory path
// (e.g. ./lib) resolves to ./lib/default.nix and shows the module's type.
func TestNixDirectoryPathHover(t *testing.T) {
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
		"/lib/default.nix": `{ x = 1; y = "hello"; }`,
		"/test.nix":        "let\n  lib = import ./lib;\nin\n  lib",
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	nixSrc := file.Text()

	// Test: hovering over the 'lib' variable reference should show the module type
	t.Run("directory_import_variable", func(t *testing.T) {
		libRefIdx := strings.LastIndex(nixSrc, "lib")
		node := astnav.GetTouchingPropertyName(file, libRefIdx)
		if node == nil {
			t.Fatal("no node at lib reference")
		}
		sym := c.GetSymbolAtLocation(node)
		if sym == nil {
			t.Fatal("no symbol for lib reference")
		}
		tp := c.GetTypeOfSymbolAtLocation(sym, node)
		if tp == nil {
			t.Fatal("no type")
		}
		typeStr := c.TypeToString(tp)
		t.Logf("type of 'lib' variable: %s", typeStr)
		if !strings.Contains(typeStr, "x") || !strings.Contains(typeStr, "number") {
			t.Errorf("expected module type with x: number in %q", typeStr)
		}
	})

	// Test: the path literal ./lib should have the __import brand
	t.Run("directory_path_brand", func(t *testing.T) {
		pathIdx := strings.Index(nixSrc, "./lib")
		if pathIdx < 0 {
			t.Fatal("could not find ./lib in source")
		}
		token := astnav.GetTouchingToken(file, pathIdx)
		if token == nil {
			t.Fatal("no token at path position")
		}
		// Should be inside an AsExpression with the __import brand
		if token.Parent == nil || token.Parent.Kind != ast.KindAsExpression {
			t.Fatalf("expected parent AsExpression for directory path, got %v (kind=%s)", token.Parent, token.Kind)
		}
		tp := c.GetTypeAtLocation(token.Parent)
		typeStr := c.TypeToString(tp)
		t.Logf("type at directory path AsExpression: %s", typeStr)
		if !strings.Contains(typeStr, "__import") {
			t.Errorf("expected branded type with __import, got %q", typeStr)
		}
	})
}

// TestNixPathHoverShowsModule verifies that hovering over a .nix path expression
// (e.g. ./foo.nix) shows the module's type, not just "string".
func TestNixPathHoverShowsModule(t *testing.T) {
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
		"/foo.nix":  `{ x = 1; y = "hello"; }`,
		"/test.nix": "let\n  path = ./foo.nix;\nin\n  path",
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	nixSrc := file.Text()

	// Test 1: hovering over the string literal "./foo.nix" itself
	t.Run("path_literal", func(t *testing.T) {
		pathIdx := strings.Index(nixSrc, "./foo.nix")
		if pathIdx < 0 {
			t.Fatal("could not find './foo.nix' in source")
		}

		// GetTouchingToken finds the StringLiteral
		token := astnav.GetTouchingToken(file, pathIdx)
		if token == nil {
			t.Fatalf("GetTouchingToken(%d) returned nil", pathIdx)
		}
		if token.Kind != ast.KindStringLiteral {
			t.Fatalf("token kind = %s, want StringLiteral", token.Kind)
		}

		// The string literal itself has no symbol, but its parent AsExpression
		// has the phantom type. The hover handler should fall back to showing
		// the type of the AsExpression.
		if token.Parent == nil || token.Parent.Kind != ast.KindAsExpression {
			t.Fatalf("expected parent AsExpression, got %v", token.Parent)
		}
		tp := c.GetTypeAtLocation(token.Parent)
		if tp == nil {
			t.Fatal("type of AsExpression is nil")
		}
		typeStr := c.TypeToString(tp)
		t.Logf("type at path literal: %s", typeStr)
		if !strings.Contains(typeStr, "x") || !strings.Contains(typeStr, "number") {
			t.Errorf("expected module type with x: number in %q", typeStr)
		}
	})

	// Test 2: hovering over the 'path' variable reference
	t.Run("path_variable", func(t *testing.T) {
		pathRefIdx := strings.LastIndex(nixSrc, "path")
		node := astnav.GetTouchingPropertyName(file, pathRefIdx)
		if node == nil {
			t.Fatal("no node at path reference")
		}
		sym := c.GetSymbolAtLocation(node)
		if sym == nil {
			t.Fatal("no symbol for path reference")
		}
		tp := c.GetTypeOfSymbolAtLocation(sym, node)
		if tp == nil {
			t.Fatal("no type")
		}
		typeStr := c.TypeToString(tp)
		t.Logf("type of 'path' variable: %s", typeStr)
		if !strings.Contains(typeStr, "x") || !strings.Contains(typeStr, "number") {
			t.Errorf("expected module type with x: number in %q", typeStr)
		}
	})
}

// TestNixPathHoverUnresolved verifies that hovering over an unresolvable .nix path
// still works (shows string type, no crash).
func TestNixPathHoverUnresolved(t *testing.T) {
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
		"/test.nix": "let\n  path = ./nonexistent.nix;\nin\n  path",
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	nixSrc := file.Text()
	pathIdx := strings.Index(nixSrc, "./nonexistent.nix")
	token := astnav.GetTouchingToken(file, pathIdx)
	if token == nil {
		t.Fatal("no token")
	}
	if token.Parent != nil && token.Parent.Kind == ast.KindAsExpression {
		tp := c.GetTypeAtLocation(token.Parent)
		if tp != nil {
			typeStr := c.TypeToString(tp)
			t.Logf("type at unresolved path: %s", typeStr)
			// Should contain string, __import should be any
			if !strings.Contains(typeStr, "string") {
				t.Errorf("expected string in type, got %q", typeStr)
			}
		}
	}
}

// TestNixPathGoToDefinition verifies that ctrl+click on a .nix path expression
// (e.g. ./foo.nix) navigates to the target file.
func TestNixPathGoToDefinition(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
`,
		"/foo.nix":  `{ x = 1; y = "hello"; }`,
		"/test.nix": "let\n  path = ./foo.nix;\nin\n  path",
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

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	nixSrc := file.Text()
	pathIdx := strings.Index(nixSrc, "./foo.nix")
	if pathIdx < 0 {
		t.Fatal("could not find './foo.nix' in source")
	}

	// Simulate what ProvideDefinition does: getReferenceAtPosition
	node := astnav.GetTouchingToken(file, pathIdx)
	if node == nil {
		t.Fatal("GetTouchingToken returned nil")
	}
	if node.Kind != ast.KindStringLiteral {
		t.Fatalf("token kind = %s, want StringLiteral", node.Kind)
	}

	// The string literal should be inside an AsExpression (phantom type)
	if node.Parent == nil || node.Parent.Kind != ast.KindAsExpression {
		t.Fatalf("parent kind = %v, want AsExpression", node.Parent)
	}

	// Resolve the path — this is what getReferenceAtPosition does via the nix fallback
	dir := tspath.GetDirectoryPath(file.FileName())
	resolved := tspath.NormalizePath(tspath.CombinePaths(dir, node.Text()))
	target := p.GetSourceFile(resolved)
	if target == nil {
		t.Fatalf("could not resolve %q to a source file (resolved to %q)", node.Text(), resolved)
	}
	if target.FileName() != "/foo.nix" {
		t.Errorf("resolved to %q, want /foo.nix", target.FileName())
	}
	t.Logf("ctrl+click on %q resolves to %s", node.Text(), target.FileName())
}

// TestNixPathHoverInClassTransform verifies that hovering over a .nix path
// inside a class-transformed file (like lib/default.nix) works correctly.
func TestNixPathHoverInClassTransform(t *testing.T) {
	t.Parallel()

	// Simulates lib/default.nix pattern: makeExtensible' (self: let callLibs = ...; in { trivial = callLibs ./trivial.nix; })
	mainSrc := `/* @ts:
import type { default as MainFn } from "./main.nix";
*/
let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible = rattrs: rattrs rattrs;
in
makeExtensible (self: let
  callLibs = file: import file;
in {
  trivial = callLibs ./trivial.nix;
})`

	trivialSrc := `{ x = 1; y = "hello"; }`

	fs := vfstest.FromMap(map[string]string{
		"/main.nix":      mainSrc,
		"/trivial.nix":   trivialSrc,
		"/builtins.d.ts": `declare const builtins: any;`,
		"/tsconfig.json": `{
			"compilerOptions": { "noLib": true, "moduleResolution": "bundler", "allowArbitraryExtensions": true },
			"files": ["builtins.d.ts", "main.nix", "trivial.nix"]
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

	file := p.GetSourceFile("/main.nix")
	if file == nil {
		t.Fatal("could not get source file /main.nix")
	}

	// Find the position of "./trivial.nix" in the source
	pathIdx := strings.Index(mainSrc, "./trivial.nix")
	if pathIdx < 0 {
		t.Fatal("could not find ./trivial.nix in source")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Get the token at the path position
	token := astnav.GetTouchingToken(file, pathIdx+2) // middle of path
	if token == nil {
		t.Fatal("GetTouchingToken returned nil at path position")
	}
	t.Logf("token kind=%s text=%q", token.Kind, token.Text())

	sym := c.GetSymbolAtLocation(token)
	if sym != nil {
		t.Logf("symbol: %s", sym.Name)
	}

	// GetTypeAtLocation on the string literal returns the literal type.
	// The branded type is on the parent AsExpression.
	typ := c.GetTypeAtLocation(token)
	typeStr := c.TypeToString(typ)
	t.Logf("type at string literal: %s", typeStr)

	if token.Parent == nil || token.Parent.Kind != ast.KindAsExpression {
		t.Fatalf("expected parent AsExpression, got %v", token.Parent)
	}
	parentType := c.GetTypeAtLocation(token.Parent)
	parentTypeStr := c.TypeToString(parentType)
	t.Logf("type at AsExpression: %s", parentTypeStr)

	if !strings.Contains(parentTypeStr, "__import") {
		t.Errorf("expected branded type with __import on AsExpression, got %q", parentTypeStr)
	}
}
