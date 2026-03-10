package nixtest

import (
	"testing"
)

// TestLetAnnotationTypescript verifies that a @ts: annotation
// on a let binding applies only to that binding, not subsequent ones.
func TestLetAnnotationTypescript(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `{ }:
let
  # @ts: (x: number) => number
  double = x: x * 2;

  # Unannotated — should be inferred, NOT get double's type
  myList = [ 1 2 3 ];
in
{ inherit double myList; }`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, code := range codes {
		t.Logf("diagnostic: TS%d", code)
	}
	// TS2322 would appear if myList gets double's function type
	if containsCode(codes, 2322) {
		t.Errorf("TS2322: annotation leaked from double to myList")
	}
}

// TestLetAnnotationNixSig verifies that a nix :: type signature
// applies only to the annotated binding.
func TestLetAnnotationNixSig(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `{ }:
let
  /**
    # Type
    ` + "```" + `
    greet :: String -> String
    ` + "```" + `
  */
  greet = name: "hello";

  # Should be inferred as number, not String -> String
  count = 42;
in
{ inherit greet count; }`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, code := range codes {
		t.Logf("diagnostic: TS%d", code)
	}
	if containsCode(codes, 2322) {
		t.Errorf("TS2322: annotation leaked from greet to count")
	}
}

// TestRecAnnotationTypescript verifies that a @ts: annotation
// on a rec binding applies only to that binding.
func TestRecAnnotationTypescript(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `rec {
  # @ts: number
  magicNumber = 42;

  # Should be inferred, not get magicNumber's explicit 'number' annotation
  doubleMagic = magicNumber * 2;
}`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	for _, code := range codes {
		t.Logf("diagnostic: TS%d", code)
	}
	// Should have zero errors — doubleMagic should infer as number from multiplication
	if len(codes) > 0 {
		t.Errorf("expected zero errors, got %d diagnostics", len(codes))
	}
}

// TestRecInferenceWithoutAnnotation verifies that rec bindings without
// annotations are inferred from their initializers (not typed as `any`).
func TestRecInferenceWithoutAnnotation(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `rec {
  x = 42;
  y = x + 1;
  name = "hello";
}`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	codes := getDiagnosticCodes(t, p, "/test.nix")
	if len(codes) > 0 {
		t.Errorf("expected zero errors, got %d diagnostics", len(codes))
		for _, code := range codes {
			t.Logf("  TS%d", code)
		}
	}
	_ = c
}

// TestLetInferenceWithoutAnnotation verifies that let bindings without
// annotations are inferred from their initializers.
func TestLetInferenceWithoutAnnotation(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `{ }:
let
  x = 42;
  name = "hello";
  xs = [ 1 2 3 ];
in
{ inherit x name xs; }`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	if len(codes) > 0 {
		t.Errorf("expected zero errors, got %d diagnostics", len(codes))
		for _, code := range codes {
			t.Logf("  TS%d", code)
		}
	}
}

// TestAnnotationDoesNotLeakToProperties verifies that annotations on
// regular (non-rec) attrset properties don't cause type errors, since
// property assignments don't take type annotations in TS object literals.
func TestAnnotationDoesNotLeakToProperties(t *testing.T) {
	t.Parallel()

	p := nixProgram(t, map[string]string{
		"/test.nix": `{
  name = "test";
  count = 42;
  xs = [ 1 2 3 ];
}`,
	})

	codes := getDiagnosticCodes(t, p, "/test.nix")
	if len(codes) > 0 {
		t.Errorf("expected zero errors, got %d diagnostics", len(codes))
		for _, code := range codes {
			t.Logf("  TS%d", code)
		}
	}
}
