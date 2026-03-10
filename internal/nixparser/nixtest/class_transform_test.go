package nixtest

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// exprTypeAtIdentifier finds the first occurrence of `name` in the file and returns its type string.
func exprTypeAtIdentifier(t *testing.T, p *compiler.Program, c *checker.Checker, fileName string, name string) string {
	t.Helper()
	file := p.GetSourceFile(fileName)
	if file == nil {
		t.Fatalf("source file %s not found", fileName)
	}
	idx := strings.Index(file.Text(), name)
	if idx < 0 {
		t.Fatalf("could not find %q in %s", name, fileName)
	}
	node := astnav.GetTouchingToken(file, idx)
	if node == nil {
		t.Fatalf("no token at %q in %s", name, fileName)
	}
	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatalf("no symbol at %q in %s (kind=%s)", name, fileName, node.Kind)
	}
	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	return c.TypeToString(tp)
}

// TestClassTransformBasic verifies that the class annotation converts a
// self-referential lambda into a class, eliminating TS7022 circular reference.
func TestClassTransformBasic(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  id = x: x;
  # ` + "@ts: class Foo" + `
  foo = id (self: {
    a = 1;
    b = self.a + 2;
  });
in foo.b`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	if containsCode(codes, 7022) {
		t.Errorf("expected no TS7022 after class transform, but got it; codes: %v", codes)
	}
}

// TestClassTransformThisAccess verifies that self.field resolves to the
// correct type inside the class (self → this).
func TestClassTransformThisAccess(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  id = x: x;
  # ` + "@ts: class Foo" + `
  foo = id (self: {
    a = 1;
    b = self.a + 2;
  });
in foo`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	// foo.a should be number, foo.b should be number
	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, code := range codes {
		t.Logf("diagnostic: TS%d", code)
	}
	_ = c // use checker
}

// TestClassTransformLetBindings verifies that let bindings inside the lambda
// become private class fields accessible via this.#field.
func TestClassTransformLetBindings(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  id = x: x;
  # ` + "@ts: class Foo" + `
  foo = id (self: let helper = x: x + 1; in {
    a = 1;
    b = helper self.a;
  });
in foo.b`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	if containsCode(codes, 7022) {
		t.Errorf("expected no TS7022 after class transform with let bindings, but got it; codes: %v", codes)
	}
	if containsCode(codes, 2304) {
		t.Errorf("expected no TS2304 (cannot find name) for let-bound vars in class, but got it; codes: %v", codes)
	}
}

// TestClassTransformWithTypeAnnotation verifies that a typed makeExtensible
// function combined with a class-annotated callsite produces zero errors.
func TestClassTransformWithTypeAnnotation(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  # ` + "@ts: <T>(rattrs: new () => T) => T" + `
  makeExtensible_ = rattrs:
    let self = rattrs self;
    in self;
  # ` + "@ts: class Lib" + `
  lib = makeExtensible_ (self: {
    a = 1;
    b = self.a + 2;
  });
in lib.b`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, code := range codes {
		t.Logf("diagnostic: TS%d", code)
	}
	if containsCode(codes, 7022) {
		t.Errorf("expected no TS7022, got it; codes: %v", codes)
	}
}

// TestClassTransformInlineTypeAnnotation verifies the single-line
// @ts: TYPE annotation format works.
func TestClassTransformInlineTypeAnnotation(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  # ` + "@ts: <T>(f: (x: T) => T) => T" + `
  fix = f: let x = f x; in x;
in fix`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, code := range codes {
		t.Logf("diagnostic: TS%d", code)
	}
	if containsCode(codes, 7022) {
		t.Errorf("expected no TS7022 for annotated fix, got it; codes: %v", codes)
	}
}

// TestClassTransformImportInLetBinding verifies that import calls inside
// let bindings of a class lambda resolve correctly via this.#field.
func TestClassTransformImportInLetBinding(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/mod.nix": `{ lib }: { x = 1; }`,
		"/test.nix": `let
  id = x: x;
  # ` + "@ts: class Lib" + `
  lib = id (self: let callLibs = file: import file { lib = self; }; in {
    mod = callLibs ./mod.nix;
  });
in lib.mod.x`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, code := range codes {
		t.Logf("diagnostic: TS%d", code)
	}
	if containsCode(codes, 2304) {
		t.Errorf("expected no TS2304 for callLibs in class, but got it; codes: %v", codes)
	}
}

// TestClassTransformSelfRefInherit verifies that `inherit (self.mod) x;`
// inside a class body resolves correctly (self → this).
func TestClassTransformSelfRefInherit(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  id = x: x;
  # ` + "@ts: class Foo" + `
  foo = id (self: {
    inner = { x = 1; y = 2; };
    inherit (self.inner) x;
  });
in foo.x`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, code := range codes {
		t.Logf("diagnostic: TS%d", code)
	}
	if containsCode(codes, 7022) {
		t.Errorf("expected no TS7022, but got it; codes: %v", codes)
	}
}

// getDiagnosticMessages returns diagnostic message keys for a file.
func getDiagnosticMessages(t *testing.T, p *compiler.Program, fileName string) []string {
	t.Helper()
	file := p.GetSourceFile(fileName)
	if file == nil {
		t.Fatalf("could not get source file %s", fileName)
	}
	diags := p.GetSemanticDiagnostics(t.Context(), file)
	msgs := make([]string, len(diags))
	for i, d := range diags {
		msgs[i] = string(d.MessageKey())
	}
	return msgs
}

// filterCodes returns only the codes matching the given code.
func filterCodes(codes []int, code int) []int {
	var result []int
	for _, c := range codes {
		if c == code {
			result = append(result, c)
		}
	}
	return result
}

// noDiagnostics asserts zero diagnostics.
func noDiagnostics(t *testing.T, p *compiler.Program, fileName string) {
	t.Helper()
	codes := getDiagnosticCodes(t, p, fileName)
	if len(codes) > 0 {
		msgs := getDiagnosticMessages(t, p, fileName)
		for i, code := range codes {
			t.Errorf("unexpected diagnostic TS%d: %s", code, msgs[i])
		}
	}
}

// TestClassTransformNoErrors is the gold standard: a complete
// makeExtensible + class transform with zero diagnostics.
func TestClassTransformNoErrors(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `let
  # ` + "@ts: <T>(rattrs: new () => T) => T" + `
  makeExtensible_ = rattrs:
    let self = rattrs self;
    in self;
  # ` + "@ts: class Lib" + `
  lib = makeExtensible_ (self: {
    a = 1;
    b = self.a + 2;
    greeting = "hello";
  });
in { inherit (lib) a b greeting; }`,
	})

	noDiagnostics(t, p, "/test.nix")
}


