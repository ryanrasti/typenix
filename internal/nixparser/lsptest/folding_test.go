package lsptest

import (
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/ls"
	"github.com/microsoft/typescript-go/internal/ls/autoimport"
	"github.com/microsoft/typescript-go/internal/ls/lsconv"
	"github.com/microsoft/typescript-go/internal/ls/lsutil"
	"github.com/microsoft/typescript-go/internal/lsp/lsproto"
	"github.com/microsoft/typescript-go/internal/sourcemap"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/vfs"
	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

// TestFoldingRangeWithDeclareConst verifies that folding ranges don't crash
// when a .nix file has @ts blocks with both import type and declare const
// statements. The declare const is parsed as a non-import statement adjacent
// to import statements, which caused a nil pointer dereference in
// FindChildOfKind when looking for ImportKeyword.
func TestFoldingRangeWithDeclareConst(t *testing.T) {
	t.Parallel()

	nixSrc := `/* @ts:
import type { Lib } from "./lib.nix";
import type { default as AllPkgsFn } from "./test.nix";
export type Nixpkgs = ReturnType<typeof AllPkgsFn>;
declare const callPackage: <F extends string>(fn: F, args: any) => any;
*/
{ lib }:
{
  foo = callPackage ./foo.nix {};
}
`
	libSrc := `{ x = 1; }`
	fooSrc := `{ lib }: { name = "foo"; }`

	fs := vfstest.FromMap(map[string]string{
		"/test.nix":      nixSrc,
		"/lib.nix":       libSrc,
		"/foo.nix":       fooSrc,
		"/builtins.d.ts": `declare const builtins: any;`,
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

	// Verify the file has import-like statements from the @ts block
	hasImport := false
	for _, stmt := range file.Statements.Nodes {
		if ast.IsAnyImportSyntax(stmt) {
			hasImport = true
			break
		}
	}
	if !hasImport {
		t.Fatal("expected at least one import statement from @ts block")
	}

	// Create a LanguageService and request folding ranges — this used to panic
	// with nil pointer dereference when declare const was adjacent to imports
	lsHost := &minimalLSHost{fs: fs}
	langService := ls.NewLanguageService("/", p, lsHost, "/test.nix")
	_, err := langService.ProvideFoldingRange(t.Context(), "file:///test.nix")
	if err != nil {
		t.Fatalf("ProvideFoldingRange returned error: %v", err)
	}
}

// minimalLSHost implements ls.Host for testing purposes.
type minimalLSHost struct {
	fs vfs.FS
}

func (h *minimalLSHost) UseCaseSensitiveFileNames() bool { return true }
func (h *minimalLSHost) ReadFile(path string) (string, bool) {
	return h.fs.ReadFile(path)
}
func (h *minimalLSHost) Converters() *lsconv.Converters {
	return lsconv.NewConverters(lsproto.PositionEncodingKindUTF16, func(fileName string) *lsconv.LSPLineMap {
		content, ok := h.fs.ReadFile(fileName)
		if !ok {
			return lsconv.ComputeLSPLineStarts("")
		}
		return lsconv.ComputeLSPLineStarts(content)
	})
}
func (h *minimalLSHost) GetPreferences(file string) *lsutil.UserPreferences {
	return &lsutil.UserPreferences{}
}
func (h *minimalLSHost) GetECMALineInfo(fileName string) *sourcemap.ECMALineInfo {
	return nil
}
func (h *minimalLSHost) AutoImportRegistry() *autoimport.Registry {
	return nil
}
func (h *minimalLSHost) ReadDirectory(currentDir string, path string, extensions []string, excludes []string, includes []string, depth *int) []string {
	return nil
}
func (h *minimalLSHost) GetDirectories(path string) []string {
	return nil
}
func (h *minimalLSHost) DirectoryExists(path string) bool {
	return false
}
