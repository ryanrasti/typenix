package nixtest

import (
	"strings"
	"testing"
)

// TS2353: "Object literal may only specify known properties".
// TS2561: same, with a did-you-mean suggestion.
// TS2322: "Type X is not assignable to type Y".
const (
	excessProperty    = 2353
	excessPropertyDYM = 2561
	notAssignable     = 2322
)

const moduleTypes = `
interface ServiceOpts { enable?: boolean; port?: number }
interface Defs { services?: { demo?: ServiceOpts } }
type Module = (args: { lib: any; [key: string]: any }) => Defs;
`

func TestReturnTypeCatchesTypoedAttribute(t *testing.T) {
	t.Parallel()
	p := nixProgram(t, map[string]string{
		"/types.d.ts": moduleTypes,
		"/mod.nix":    "# @ts: Module\n{ lib, ... }: { services.demo.enabel = true; }",
	})
	codes := getDiagnosticCodes(t, p, "/mod.nix")
	if !containsCode(codes, excessPropertyDYM) && !containsCode(codes, excessProperty) {
		t.Errorf("expected an excess-property diagnostic for 'enabel', got %v", codes)
	}
}

func TestReturnTypeCatchesWrongValueType(t *testing.T) {
	t.Parallel()
	p := nixProgram(t, map[string]string{
		"/types.d.ts": moduleTypes,
		"/mod.nix":    "# @ts: Module\n{ lib, ... }: { services.demo.port = \"11434\"; }",
	})
	codes := getDiagnosticCodes(t, p, "/mod.nix")
	if !containsCode(codes, notAssignable) {
		t.Errorf("expected TS2322 for a string port, got %v", codes)
	}
}

func TestReturnTypeAcceptsCorrectModule(t *testing.T) {
	t.Parallel()
	p := nixProgram(t, map[string]string{
		"/types.d.ts": moduleTypes,
		"/mod.nix":    "# @ts: Module\n{ lib, ... }: { services.demo.enable = true; services.demo.port = 11434; }",
	})
	if codes := getDiagnosticCodes(t, p, "/mod.nix"); len(codes) != 0 {
		t.Errorf("expected no diagnostics on a correct module, got %v", codes)
	}
}

func TestWithoutReturnTypeTypoIsNotAnError(t *testing.T) {
	t.Parallel()
	p := nixProgram(t, map[string]string{
		"/types.d.ts": moduleTypes,
		"/mod.nix":    "# @ts: { lib: any; [key: string]: any }\n{ lib, ... }: { services.demo.enabel = true; }",
	})
	codes := getDiagnosticCodes(t, p, "/mod.nix")
	if containsCode(codes, excessProperty) || containsCode(codes, excessPropertyDYM) {
		t.Errorf("a parameter-only annotation must not check the return value, got %v", codes)
	}
}

// TS2304: "Cannot find name". Regression for a bare `# @ts:` reference that
// doesn't resolve (the ordinary editing state before generated types exist,
// e.g. `# @ts: NixosModule` written ahead of codegen). classifyAnnotation's
// conditional-type rewrite synthesizes text much longer than the annotation
// it replaces; positioning it wrong crashed the checker (see the parser.go
// classifyAnnotation / parseTSTypeExpressionAt comments for the full story).
func TestUnresolvedAliasReferenceDoesNotPanicOrDuplicate(t *testing.T) {
	t.Parallel()
	const cannotFindName = 2304
	source := "# @ts: Unknown\n{ lib, ... }: { a = lib; }"
	formalsStart := strings.Index(source, "{")

	p := nixProgram(t, map[string]string{
		"/mod.nix": source,
	})
	file := p.GetSourceFile("/mod.nix")
	diags := p.GetSemanticDiagnostics(t.Context(), file) // must not panic

	matches := 0
	for _, d := range diags {
		if int(d.Code()) != cannotFindName {
			continue
		}
		matches++
		if d.Pos() < formalsStart || d.End() > len(source) {
			t.Errorf("TS2304 range [%d,%d) escapes the formals/file (formals start %d, file len %d)", d.Pos(), d.End(), formalsStart, len(source))
		}
	}
	if matches != 1 {
		var codes []int
		for _, d := range diags {
			codes = append(codes, int(d.Code()))
		}
		t.Errorf("expected exactly one TS2304 for the unresolved alias, got %d matches in %v", matches, codes)
	}
}

// Regression for the production alias path with a NON-function reference:
// classifyAnnotation's reference branch must leave a plain (non-function)
// annotation behaving exactly as it did before this feature -- the parameter
// still gets its type from the referenced interface, and the return value
// (an arbitrary attrset, since Opts isn't callable) is never checked.
func TestNonFunctionAliasStillTypesParameterAndSkipsReturnCheck(t *testing.T) {
	t.Parallel()
	p := nixProgram(t, map[string]string{
		"/types.d.ts": `interface Opts { lib: number; stdenv: string; }`,
		"/mod.nix":    "# @ts: Opts\n{ lib, stdenv }: { unknownAttr = true; }",
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	typ := exprTypeAtIdentifier(t, p, c, "/mod.nix", "lib,")
	if typ != "number" {
		t.Errorf("expected lib: number (from Opts), got %s", typ)
	}

	codes := getDiagnosticCodes(t, p, "/mod.nix")
	if containsCode(codes, excessProperty) || containsCode(codes, excessPropertyDYM) {
		t.Errorf("a non-function reference annotation must not check the return value, got %v", codes)
	}
}

// Same regression as above for the literal function-type form: `# @ts:
// (args: A) => R` where R doesn't resolve yet. splitFunctionType hands back
// R with the positions the wrapper parse gave it, which sit past the formals
// by the width of `(args: A) => `; on a body shorter than that they land past
// end-of-file and the checker panics computing the TS2304's range.
func TestUnresolvedLiteralFunctionReturnDoesNotPanicOrDuplicate(t *testing.T) {
	t.Parallel()
	const cannotFindName = 2304
	source := "# @ts: (args: { lib: any; [key: string]: any }) => Unknownn\n{ lib, ... }: {}"
	formalsStart := strings.Index(source, "{ lib")

	p := nixProgram(t, map[string]string{
		"/mod.nix": source,
	})
	file := p.GetSourceFile("/mod.nix")
	diags := p.GetSemanticDiagnostics(t.Context(), file) // must not panic

	matches := 0
	for _, d := range diags {
		if int(d.Code()) != cannotFindName {
			continue
		}
		matches++
		if d.Pos() < formalsStart || d.End() > len(source) {
			t.Errorf("TS2304 range [%d,%d) escapes the formals/file (formals start %d, file len %d)", d.Pos(), d.End(), formalsStart, len(source))
		}
	}
	if matches != 1 {
		var codes []int
		for _, d := range diags {
			codes = append(codes, int(d.Code()))
		}
		t.Errorf("expected exactly one TS2304 for the unresolved return type, got %d matches in %v", matches, codes)
	}
}

// The parameter side of a literal function type has the same latent hazard:
// a long A whose unresolvable member sits past the end of a short body.
func TestUnresolvedLiteralFunctionParameterDoesNotPanicOrDuplicate(t *testing.T) {
	t.Parallel()
	const cannotFindName = 2304
	source := "# @ts: (args: { lib: any; [key: string]: any; config: Unknownn }) => any\n{ lib, ... }: {}"
	formalsStart := strings.Index(source, "{ lib")

	p := nixProgram(t, map[string]string{
		"/mod.nix": source,
	})
	file := p.GetSourceFile("/mod.nix")
	diags := p.GetSemanticDiagnostics(t.Context(), file) // must not panic

	matches := 0
	for _, d := range diags {
		if int(d.Code()) != cannotFindName {
			continue
		}
		matches++
		if d.Pos() < formalsStart || d.End() > len(source) {
			t.Errorf("TS2304 range [%d,%d) escapes the formals/file (formals start %d, file len %d)", d.Pos(), d.End(), formalsStart, len(source))
		}
	}
	if matches != 1 {
		var codes []int
		for _, d := range diags {
			codes = append(codes, int(d.Code()))
		}
		t.Errorf("expected exactly one TS2304 for the unresolved parameter member, got %d matches in %v", matches, codes)
	}
}

// Collapsing a literal function annotation onto the formals (see
// classifyAnnotation) must not change what the checker makes of compound
// parameter types, whose parent and child nodes now share one range. Lib-free
// shapes only: the harness runs with noLib, so `T[]` has no Array to resolve.
func TestLiteralFunctionCompoundParameterTypesSurviveCollapse(t *testing.T) {
	t.Parallel()
	p := nixProgram(t, map[string]string{
		"/mod.nix": "# @ts: (args: { pkgs: string | number; cfg: { port: string }; mk: (x: number) => string }) => any\n{ pkgs, cfg, mk }: { a = pkgs; b = cfg; c = mk; }",
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	want := map[string]string{
		"pkgs,": "string | number",
		"cfg,":  "{ port: string; }",
		"mk }":  "(x: number) => string",
	}
	for probe, expected := range want {
		if typ := exprTypeAtIdentifier(t, p, c, "/mod.nix", probe); typ != expected {
			t.Errorf("at %q: expected %s, got %s", probe, expected, typ)
		}
	}
}
