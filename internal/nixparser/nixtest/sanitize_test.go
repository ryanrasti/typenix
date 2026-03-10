package nixtest

import (
	"testing"
)

// TestPropertyAccessReservedWord verifies that property access on reserved
// words works without sanitization. `lib.throw` should stay `lib.throw`,
// not become `lib._throw`.
func TestPropertyAccessReservedWord(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  lib = { throw = x: x; };
in
  lib.throw "hello"`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	// TS2339 = Property does not exist on type
	if containsCode(codes, 2339) {
		t.Errorf("TS2339: property access on reserved word 'throw' should not be sanitized")
	}
}

// TestPropertyDefinitionReservedWord verifies that property names in object
// literals are NOT sanitized. `{ throw = 1; }` should emit `{ throw: 1 }`
// not `{ _throw: 1 }`.
func TestPropertyDefinitionReservedWord(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  x = { throw = 1; import = 2; };
in
  x.throw + x.import`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	if containsCode(codes, 2339) {
		t.Errorf("TS2339: property definition with reserved word should not be sanitized")
	}
}

// TestInheritReservedWord verifies that `inherit throw;` produces
// `{ throw: _throw }` — property name unsanitized, value from sanitized variable.
func TestInheritReservedWord(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/builtins.d.ts": `
interface Builtins {
  import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any;
  throw(s: string): never;
}
declare const builtins: Builtins;
declare function _throw(s: string): never;
type Path = string & { readonly __nixPath: unique symbol };
`,
		"/test.nix": `let
  throw = builtins.throw;
  x = { inherit throw; };
in
  x.throw "hello"`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	// Property 'throw' should exist on x (unsanitized property name)
	if containsCode(codes, 2339) || containsCode(codes, 2551) {
		t.Errorf("TS2339/2551: inherit of reserved word should produce unsanitized property name, got: %v", codes)
	}
}

// TestInheritFromReservedWord verifies that `inherit (builtins) throw;`
// produces `{ throw: builtins.throw }` — both property name and access unsanitized.
func TestInheritFromReservedWord(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  x = { inherit (builtins) throw; };
in
  x.throw "hello"`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	if containsCode(codes, 2339) || containsCode(codes, 2551) {
		t.Errorf("TS2339/2551: inherit-from of reserved word should produce unsanitized property name and access, got: %v", codes)
	}
}

// TestLetBindingReservedWord verifies that let bindings with reserved words
// ARE sanitized as variable names. `let throw = 1; in throw` should become
// `var _throw = 1; _throw`.
func TestLetBindingReservedWord(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  throw = x: x;
  import = x: x;
in
  throw (import 1)`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	// Should have no errors — reserved words as let bindings should be
	// properly sanitized to _throw, _import, etc.
	if containsCode(codes, 2304) {
		t.Errorf("TS2304: let binding with reserved word should be properly sanitized")
	}
}

// TestWithExpressionReservedWord verifies that `with builtins; throw "msg"`
// accesses the property without sanitization: `(builtins as any).throw("msg")`
func TestWithExpressionReservedWord(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `with builtins; throw "hello"`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	// Should not error — `(builtins as any).throw("hello")` is valid
	if containsCode(codes, 2304) || containsCode(codes, 2339) || containsCode(codes, 2349) {
		t.Errorf("with expression accessing reserved word property should not error, got: %v", codes)
	}
}

// TestRecAttrsetReservedWord verifies that rec attrsets with reserved word
// property names work correctly.
func TestRecAttrsetReservedWord(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  x = rec { throw = 1; other = throw + 1; };
in
  x.throw + x.other`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	if containsCode(codes, 2339) {
		t.Errorf("TS2339: rec attrset with reserved word property should be accessible")
	}
}

// TestBuiltinsDotThrow verifies that `builtins.throw` works without sanitization.
func TestBuiltinsDotThrow(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `builtins.throw "error message"`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	// TS2551 = "Did you mean..." (close property name match)
	if containsCode(codes, 2339) || containsCode(codes, 2551) {
		t.Errorf("builtins.throw should not be sanitized, got: %v", codes)
	}
}

// TestClassTransformReservedWord verifies that class-transformed attrsets
// with reserved word properties are accessible. This matches the real-world
// pattern where lib.throw is accessed on a makeExtensible'd class.
func TestClassTransformReservedWord(t *testing.T) {
	t.Parallel()

	bt := "```"
	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  # ` + bt + `typescript (rattrs: new () => any) => any` + bt + `
  makeExtensible = rattrs: rattrs;
  lib = makeExtensible (self: {
    throw = x: x;
    or = x: y: x;
  });
in
  lib.throw "hello"`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	if containsCode(codes, 2339) || containsCode(codes, 2551) || containsCode(codes, 2304) {
		t.Errorf("class transform with reserved word property should be accessible, got: %v", codes)
	}
}

// TestFunctionParamReservedWord verifies that function parameters with reserved
// words are properly sanitized.
func TestFunctionParamReservedWord(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  f = throw: throw + 1;
in
  f 42`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, c := range codes {
		t.Logf("diagnostic: TS%d", c)
	}
	if containsCode(codes, 2304) {
		t.Errorf("TS2304: function param with reserved word should be properly sanitized")
	}
}
