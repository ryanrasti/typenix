package nixtest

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

// nixProgram creates a program from a map of file contents, with a tsconfig
// that includes builtins.d.ts and all .nix files.
func nixProgram(t *testing.T, files map[string]string) *compiler.Program {
	t.Helper()

	if _, ok := files["/builtins.d.ts"]; !ok {
		files["/builtins.d.ts"] = `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
type Path = string & { readonly __nixPath: unique symbol };
`
	}

	// Collect .nix and .d.ts files for the tsconfig.
	var fileList []string
	for name := range files {
		if strings.HasSuffix(name, ".nix") || strings.HasSuffix(name, ".d.ts") {
			fileList = append(fileList, name[1:]) // strip leading /
		}
	}

	files["/tsconfig.json"] = `{
		"compilerOptions": {
			"noLib": true,
			"moduleResolution": "bundler",
			"allowArbitraryExtensions": true
		},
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

// getDiagnosticCodes returns all diagnostic error codes for a file.
func getDiagnosticCodes(t *testing.T, p *compiler.Program, fileName string) []int {
	t.Helper()
	file := p.GetSourceFile(fileName)
	if file == nil {
		t.Fatalf("could not get source file %s", fileName)
	}
	diags := p.GetSemanticDiagnostics(t.Context(), file)
	codes := make([]int, len(diags))
	for i, d := range diags {
		codes[i] = int(d.Code())
	}
	return codes
}

// containsCode checks if a diagnostic code is present.
func containsCode(codes []int, code int) bool {
	for _, c := range codes {
		if c == code {
			return true
		}
	}
	return false
}

// TestNixPathPhantomType verifies that a nix path expression like `./foo.nix`
// carries a phantom type with the module's exported type, so that passing it
// through builtins.import preserves the type information even when the path
// goes through a variable.
func TestNixPathPhantomType(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/foo.nix": `{ x = 1; y = 2; }`,
		"/test.nix": `let
  path = ./foo.nix;
  result = builtins.import path;
in
  result.x`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	// Find the "x" in "result.x" — should resolve to number if the
	// path phantom type flows through callLibs.
	nixSrc := file.Text()
	xOffset := strings.LastIndex(nixSrc, ".x") + 1 // position of "x" after dot
	if xOffset <= 0 {
		t.Fatal("could not find '.x' in source")
	}

	// Verify that result.x resolves and its type is number.
	// This requires the path phantom type to flow through callLibs.
	node := astnav.GetTouchingPropertyName(file, xOffset)
	if node == nil || node.Kind != ast.KindIdentifier {
		kind := "nil"
		if node != nil {
			kind = node.Kind.String()
		}
		t.Fatalf("GetTouchingPropertyName(%d) = %s, want Identifier 'x'", xOffset, kind)
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("GetSymbolAtLocation returned nil for 'x' in result.x; path phantom type not flowing through callLibs")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("GetTypeOfSymbolAtLocation returned nil")
	}
	typeStr := c.TypeToString(tp)
	if typeStr != "1" && typeStr != "number" {
		t.Errorf("type of result.x = %q, want \"1\" or \"number\"", typeStr)
	}
}

// TestNixPathPhantomCircular verifies that circular path references
// don't cause infinite recursion in the type checker. The circular import
// should degrade gracefully to `any` via NixFailAsAny.
func TestNixPathPhantomCircular(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/a.nix": `{ path = ./b.nix; x = 1; }`,
		"/b.nix": `{ path = ./a.nix; y = 2; }`,
		"/test.nix": `let
  path = ./a.nix;
  result = builtins.import path;
in
  result.x`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	// The main thing we're testing is that this doesn't crash/stack overflow.
	// Due to the circular reference, the import type degrades to `any`.
	diags := p.GetSemanticDiagnostics(t.Context(), file)
	_ = diags // just ensure no panic

	nixSrc := file.Text()
	resultIdx := strings.Index(nixSrc, "result =")
	if resultIdx < 0 {
		t.Fatal("could not find 'result =' in source")
	}
	node := astnav.GetTouchingPropertyName(file, resultIdx)
	if node == nil {
		t.Fatal("node not found for result")
	}
	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("symbol not found for result")
	}
	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("type not found for result")
	}
	typeStr := c.TypeToString(tp)
	t.Logf("type of result = %q (any is acceptable due to circular import)", typeStr)
}

// TestNixImportUnresolvedNoError verifies that `import ./nonexistent.nix`
// does not produce a "Cannot find module" error when the path can't be resolved.
// The import should gracefully degrade (the typeof import type should become any).
func TestNixImportUnresolvedNoError(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		// ./nonexistent.nix doesn't exist in the vfs
		"/test.nix": `import ./nonexistent.nix`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, code := range codes {
		t.Logf("diagnostic: TS%d", code)
	}

	// TS2307 = "Cannot find module"
	// The import transpiles to `builtins.import(...) as typeof import("./nonexistent.nix")["default"]`
	// With NixFailAsAny on the import type, this should NOT appear.
	if containsCode(codes, 2307) {
		t.Errorf("expected no TS2307 (Cannot find module) for unresolved nix import, but got it")
	}
}

// TestNixNoTS2839 verifies that TS2839 (compares objects by reference) is
// suppressed for .nix files, since nix uses structural equality.
func TestNixNoTS2839(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `{ a = 1; } == { a = 1; }`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	if containsCode(codes, 2839) {
		t.Errorf("expected no TS2839 for .nix file (nix uses deep equality), but got it")
	}
}

// TestNixNoTS2448 verifies that TS2448 (block-scoped variable used before
// declaration) is suppressed for .nix files, since nix let bindings are
// order-independent.
func TestNixNoTS2448(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  a = b;
  b = 1;
in
  a`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	if containsCode(codes, 2448) {
		t.Errorf("expected no TS2448 for .nix file (nix let bindings are order-independent), but got it")
	}
}

// TestCallLibsPhantomType reproduces the lib/default.nix pattern:
//   callLibs = file: import file { lib = self; };
//   trivial = callLibs ./trivial.nix;
// With a @ts: annotation on callLibs making it generic,
// the __import brand on ./trivial.nix flows through and `trivial`
// gets the module type instead of `any`.
func TestCallLibsPhantomType(t *testing.T) {
	t.Parallel()

	
	p := nixProgram(t, map[string]string{
		"/trivial.nix": `{ lib }:
{
  id = x: x;
  const = x: y: x;
}`,
		"/test.nix": "let\n  # @ts: <F extends string>(file: F) => F extends { readonly __import: infer M } ? M : any\n  callLibs = file: import file { lib = 1; };\n  trivial = callLibs ./trivial.nix;\nin\n{\n  inherit trivial;\n}",
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file /test.nix")
	}

	// Log diagnostics for debugging
	diags := p.GetSemanticDiagnostics(t.Context(), file)
	for _, d := range diags {
		t.Logf("DIAG: TS%d: %s %v", d.Code(), d.MessageKey(), d.MessageArgs())
	}

	nixSrc := file.Text()

	// Check type of 'trivial'
	trivialIdx := strings.Index(nixSrc, "trivial = callLibs")
	if trivialIdx < 0 {
		t.Fatal("could not find 'trivial = callLibs'")
	}
	node := astnav.GetTouchingPropertyName(file, trivialIdx)
	if node == nil {
		t.Fatal("node not found for trivial")
	}
	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("symbol not found for trivial")
	}
	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("type not found for trivial")
	}
	typeStr := c.TypeToString(tp)
	t.Logf("type of trivial = %s", typeStr)

	// trivial should NOT be `any` — it should carry the module type
	if typeStr == "any" {
		t.Errorf("trivial has type 'any', expected the module type from ./trivial.nix (e.g. { id: ...; const: ...; })")
	}
}

// TestSanitizePrefixDoubling verifies that reserved-word sanitization uses
// prefix doubling: `package` → `_package`, `_package` → `__package`, etc.
// This ensures that a user-defined `_package` doesn't collide with the
// sanitized form of `package`.
func TestSanitizePrefixDoubling(t *testing.T) {
	t.Parallel()

	t.Run("reserved_word_in_let", func(t *testing.T) {
		// `package` is a reserved word in strict mode.
		// let package = 1; in _package
		// `package` gets sanitized to `_package`, but the body reference
		// `_package` is NOT a reserved word — it stays as `_package`.
		// Wait: `_package` also gets sanitized since its base is `package`.
		// _package → __package (prefix doubling). So `_package` in body
		// becomes `__package` which doesn't match `_package` (from `package`).
		// This should produce a "cannot find name" error.
		p := nixProgram(t, map[string]string{
			"/test.nix": `let
  package = 1;
in
  _package`,
		})
		codes := getDiagnosticCodes(t, p, "/test.nix")
		// _package → __package, which doesn't exist. Should get TS2304 or TS2552.
		hasError := containsCode(codes, 2304) || containsCode(codes, 2552)
		if !hasError {
			t.Errorf("expected error for _package (should not resolve to package binding), got codes: %v", codes)
		}
	})

	t.Run("no_collision", func(t *testing.T) {
		// Both `package` and `_package` in the same let block should not collide.
		// `package` → `_package`, `_package` → `__package`.
		p := nixProgram(t, map[string]string{
			"/test.nix": `let
  package = 1;
  _package = 2;
in
  { a = package; b = _package; }`,
		})
		codes := getDiagnosticCodes(t, p, "/test.nix")
		// Should have no errors — both bindings have distinct sanitized names.
		for _, c := range codes {
			t.Errorf("unexpected error TS%d", c)
		}
	})

	t.Run("property_access_matches", func(t *testing.T) {
		// Accessing x.public should work when x has a `public` property.
		// Both definition and access sanitize to `_public`.
		p := nixProgram(t, map[string]string{
			"/test.nix": `let
  x = { public = 1; private = 2; };
in
  x.public + x.private`,
		})
		codes := getDiagnosticCodes(t, p, "/test.nix")
		for _, c := range codes {
			t.Errorf("unexpected error TS%d", c)
		}
	})
}
