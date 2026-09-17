package nixtest

import (
	"slices"
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/diagnostics"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

// nixProgramWithSignatures is nixProgram with a typenix.signatures block.
func nixProgramWithSignatures(t *testing.T, files map[string]string, signaturesJSON string) *compiler.Program {
	t.Helper()
	var fileList []string
	for name := range files {
		if strings.HasSuffix(name, ".nix") || strings.HasSuffix(name, ".d.ts") {
			fileList = append(fileList, name[1:])
		}
	}
	files["/tsconfig.json"] = `{
		"compilerOptions": { "noLib": true, "moduleResolution": "bundler", "allowArbitraryExtensions": true },
		"files": ["` + strings.Join(fileList, `", "`) + `"],
		"typenix": { "signatures": ` + signaturesJSON + ` }
	}`
	fs := bundled.WrapFS(vfstest.FromMap(files, false))
	host := compiler.NewCompilerHost("/", fs, bundled.LibPath(), nil, nil)
	parsed, errs := tsoptions.GetParsedCommandLineOfConfigFile("/tsconfig.json", &core.CompilerOptions{}, nil, host, nil)
	if len(errs) > 0 {
		t.Fatalf("config parse errors: %v", errs)
	}
	p := compiler.NewProgram(compiler.ProgramOptions{Config: parsed, Host: host})
	p.BindSourceFiles()
	return p
}

func TestGlobSignatureAppliesToMatchingFile(t *testing.T) {
	t.Parallel()
	p := nixProgramWithSignatures(t, map[string]string{
		"/types.d.ts":  moduleTypes,
		"/nixos/a.nix": "{ lib, ... }: { services.demo.enabel = true; }",
	}, `{ "nixos/**/*.nix": "Module" }`)
	codes := getDiagnosticCodes(t, p, "/nixos/a.nix")
	if !containsCode(codes, excessPropertyDYM) && !containsCode(codes, excessProperty) {
		t.Errorf("glob signature should type the module; got %v", codes)
	}
}

func TestGlobSignatureSkipsNonMatchingFile(t *testing.T) {
	t.Parallel()
	p := nixProgramWithSignatures(t, map[string]string{
		"/types.d.ts": moduleTypes,
		"/home/b.nix": "{ lib, ... }: { services.demo.enabel = true; }",
	}, `{ "nixos/**/*.nix": "Module" }`)
	if codes := getDiagnosticCodes(t, p, "/home/b.nix"); len(codes) != 0 {
		t.Errorf("non-matching file must be untouched, got %v", codes)
	}
}

func TestExplicitAnnotationBeatsGlob(t *testing.T) {
	t.Parallel()
	p := nixProgramWithSignatures(t, map[string]string{
		"/types.d.ts":  moduleTypes,
		"/nixos/c.nix": "# @ts: { lib: any; [key: string]: any }\n{ lib, ... }: { services.demo.enabel = true; }",
	}, `{ "nixos/**/*.nix": "Module" }`)
	codes := getDiagnosticCodes(t, p, "/nixos/c.nix")
	if containsCode(codes, excessProperty) || containsCode(codes, excessPropertyDYM) {
		t.Errorf("explicit parameter-only annotation must win over the glob, got %v", codes)
	}
}

func TestMalformedSignaturesBlockIsReported(t *testing.T) {
	t.Parallel()
	p := nixProgramWithSignatures(t, map[string]string{
		"/types.d.ts":  moduleTypes,
		"/nixos/d.nix": "{ lib, ... }: { }",
	}, `"Module"`)
	// GetProgramDiagnostics, not GetConfigFileParsingDiagnostics: the LSP
	// publishes only the former (internal/project/session.go), so a malformed
	// block reported through the latter would be silent in the editor.
	diags := p.GetProgramDiagnostics()
	found := false
	for _, d := range diags {
		if d.Code() != diagnostics.Compiler_option_0_requires_a_value_of_type_1.Code() {
			continue
		}
		if !slices.Equal(d.MessageArgs(), []string{"typenix.signatures", "object"}) {
			t.Errorf("expected args [typenix.signatures object], got %q: %s", d.MessageArgs(), d.String())
		}
		found = true
	}
	if !found {
		t.Error("a malformed signatures block must produce a TS5024 program diagnostic naming typenix.signatures")
	}
}

// A glob ending in `**` is what someone reaching for "every file under
// nixos/" naturally writes; `include` rejects it with TS5010 and so must the
// signatures block, through the same program diagnostics the LSP publishes.
func TestTrailingRecursiveWildcardGlobIsReported(t *testing.T) {
	t.Parallel()
	p := nixProgramWithSignatures(t, map[string]string{
		"/types.d.ts":  moduleTypes,
		"/nixos/f.nix": "{ lib, ... }: { }",
	}, `{ "nixos/**": "Module" }`)
	found := false
	for _, d := range p.GetProgramDiagnostics() {
		if d.Code() != diagnostics.File_specification_cannot_end_in_a_recursive_directory_wildcard_Asterisk_Asterisk_Colon_0.Code() {
			continue
		}
		if !slices.Equal(d.MessageArgs(), []string{"nixos/**"}) {
			t.Errorf("expected args [nixos/**], got %q: %s", d.MessageArgs(), d.String())
		}
		found = true
	}
	if !found {
		t.Error("a glob ending in ** must produce a TS5010 program diagnostic naming the pattern")
	}
}

// TestDocCommentSignatureBeatsGlob verifies the binding precedence: the
// file's own `::` doc-comment signature outranks tsconfig's glob, which is
// the lowest-priority form. The doc comment types `lib` as a number and
// gives no usable return type, so if it wins, `lib.foo` is TS2339 and the
// typo in the returned attrset goes unchecked; if the glob won instead,
// `lib` would be any and `enabel` an excess property. The signature is
// written in the doc-comment grammar (`::`, `Int`), not TypeScript syntax.
func TestDocCommentSignatureBeatsGlob(t *testing.T) {
	t.Parallel()
	const propertyDoesNotExist = 2339
	p := nixProgramWithSignatures(t, map[string]string{
		"/types.d.ts": moduleTypes,
		"/nixos/e.nix": `/**
  # Type
  ` + "```" + `
  default :: { lib :: Int } -> Any
  ` + "```" + `
*/
{ lib, ... }: { services.demo.enabel = true; x = lib.foo; }`,
	}, `{ "nixos/**/*.nix": "Module" }`)
	codes := getDiagnosticCodes(t, p, "/nixos/e.nix")
	if !containsCode(codes, propertyDoesNotExist) {
		t.Errorf("the doc-comment parameter type must apply (lib.foo on a number), got %v", codes)
	}
	if containsCode(codes, excessProperty) || containsCode(codes, excessPropertyDYM) {
		t.Errorf("the glob's return type must not apply when the file has its own doc-comment signature, got %v", codes)
	}
}

// TestGlobSignatureNotAppliedToNestedLambda verifies that the glob types only
// the file's top-level lambda, not a lambda nested inside a top-level
// attrset — even though such a nested formals conversion could be the first
// one encountered in a naive first-formals-wins walk.
func TestGlobSignatureNotAppliedToNestedLambda(t *testing.T) {
	t.Parallel()
	p := nixProgramWithSignatures(t, map[string]string{
		"/types.d.ts": moduleTypes,
		"/nixos/f.nix": `{
  mkService = { name, port }: { inherit name port; };
}`,
	}, `{ "nixos/**/*.nix": "Module" }`)
	if codes := getDiagnosticCodes(t, p, "/nixos/f.nix"); len(codes) != 0 {
		t.Errorf("glob must not apply to a nested lambda's formals, got %v", codes)
	}
}
