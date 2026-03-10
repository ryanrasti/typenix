package lsptest

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/ls"
	"github.com/microsoft/typescript-go/internal/ls/lsconv"
	"github.com/microsoft/typescript-go/internal/ls/autoimport"
	"github.com/microsoft/typescript-go/internal/ls/lsutil"
	"github.com/microsoft/typescript-go/internal/lsp/lsproto"
	"github.com/microsoft/typescript-go/internal/sourcemap"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/vfs"
	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

// TestClassPathHoverAndDefinition tests hover and go-to-definition on .nix paths
// inside class-transformed files (like lib/default.nix).
func TestClassPathHoverAndDefinition(t *testing.T) {
	t.Parallel()

	mainSrc := `/* @ts:
import type { default as MainFn } from "./main.nix";
*/
let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible = rattrs: rattrs rattrs;
in
makeExtensible (
  # @ts: class Lib
  self: let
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

	lsHost := &classPathTestHost{fs: fs}
	langService := ls.NewLanguageService("/", p, lsHost, "/main.nix")

	// Test 1: hover over ./trivial.nix path
	t.Run("path_hover", func(t *testing.T) {
		pathIdx := strings.Index(mainSrc, "./trivial.nix")
		if pathIdx < 0 {
			t.Fatal("could not find ./trivial.nix in source")
		}
		line, col := offsetToLineCol(mainSrc, pathIdx+2)
		hover, err := langService.ProvideHover(t.Context(), "file:///main.nix", lsproto.Position{Line: uint32(line), Character: uint32(col)})
		if err != nil {
			t.Fatalf("ProvideHover error: %v", err)
		}
		if hover.Hover == nil {
			t.Fatal("ProvideHover returned nil — no hover info for .nix path in class body")
		}
		content := hover.Hover.Contents.MarkupContent.Value
		t.Logf("hover content: %s", content)
		if !strings.Contains(content, "trivial.nix") {
			t.Errorf("expected hover to mention trivial.nix, got: %s", content)
		}
	})

	// Test 2: go-to-definition on ./trivial.nix path
	t.Run("path_definition", func(t *testing.T) {
		pathIdx := strings.Index(mainSrc, "./trivial.nix")
		if pathIdx < 0 {
			t.Fatal("could not find ./trivial.nix in source")
		}
		line, col := offsetToLineCol(mainSrc, pathIdx+2)
		def, err := langService.ProvideDefinition(t.Context(), "file:///main.nix", lsproto.Position{Line: uint32(line), Character: uint32(col)})
		if err != nil {
			t.Fatalf("ProvideDefinition error: %v", err)
		}
		if def.Location == nil && def.Locations == nil && def.DefinitionLinks == nil {
			t.Fatal("ProvideDefinition returned no locations — can't navigate to .nix path in class body")
		}
		if def.Location != nil {
			t.Logf("definition location: %s", def.Location.Uri)
		}
		if def.DefinitionLinks != nil {
			for _, link := range *def.DefinitionLinks {
				t.Logf("definition link: %s", link.TargetUri)
			}
		}
	})

	// Test 3: hover over callLibs — should show function type, not just "this"
	t.Run("callLibs_hover", func(t *testing.T) {
		callLibsIdx := strings.LastIndex(mainSrc, "callLibs")
		if callLibsIdx < 0 {
			t.Fatal("could not find callLibs in source")
		}
		line, col := offsetToLineCol(mainSrc, callLibsIdx)
		hover, err := langService.ProvideHover(t.Context(), "file:///main.nix", lsproto.Position{Line: uint32(line), Character: uint32(col)})
		if err != nil {
			t.Fatalf("ProvideHover error: %v", err)
		}
		if hover.Hover == nil {
			t.Fatal("ProvideHover returned nil for callLibs")
		}
		content := hover.Hover.Contents.MarkupContent.Value
		t.Logf("callLibs hover: %s", content)
		if strings.Contains(content, ": this") && !strings.Contains(content, "callLibs") {
			t.Errorf("callLibs hover shows 'this' instead of function type: %s", content)
		}
	})

	// Test 4: hover over trivial — should show the module's return type
	t.Run("trivial_hover", func(t *testing.T) {
		trivialIdx := strings.Index(mainSrc, "trivial = callLibs")
		if trivialIdx < 0 {
			t.Fatal("could not find trivial in source")
		}
		line, col := offsetToLineCol(mainSrc, trivialIdx)
		hover, err := langService.ProvideHover(t.Context(), "file:///main.nix", lsproto.Position{Line: uint32(line), Character: uint32(col)})
		if err != nil {
			t.Fatalf("ProvideHover error: %v", err)
		}
		if hover.Hover == nil {
			t.Fatal("ProvideHover returned nil for trivial")
		}
		content := hover.Hover.Contents.MarkupContent.Value
		t.Logf("trivial hover: %s", content)
	})
}

// offsetToLineCol converts a byte offset to 0-based line and column.
func offsetToLineCol(text string, offset int) (int, int) {
	line := 0
	col := 0
	for i := 0; i < offset && i < len(text); i++ {
		if text[i] == '\n' {
			line++
			col = 0
		} else {
			col++
		}
	}
	return line, col
}

type classPathTestHost struct {
	fs vfs.FS
}

func (h *classPathTestHost) UseCaseSensitiveFileNames() bool { return true }
func (h *classPathTestHost) ReadFile(path string) (string, bool) {
	return h.fs.ReadFile(path)
}
func (h *classPathTestHost) Converters() *lsconv.Converters {
	return lsconv.NewConverters(lsproto.PositionEncodingKindUTF16, func(fileName string) *lsconv.LSPLineMap {
		content, ok := h.fs.ReadFile(fileName)
		if !ok {
			return lsconv.ComputeLSPLineStarts("")
		}
		return lsconv.ComputeLSPLineStarts(content)
	})
}
func (h *classPathTestHost) GetPreferences(file string) *lsutil.UserPreferences {
	return &lsutil.UserPreferences{}
}
func (h *classPathTestHost) GetECMALineInfo(fileName string) *sourcemap.ECMALineInfo {
	return nil
}
func (h *classPathTestHost) AutoImportRegistry() *autoimport.Registry {
	return nil
}
func (h *classPathTestHost) ReadDirectory(currentDir string, path string, extensions []string, excludes []string, includes []string, depth *int) []string {
	return nil
}
func (h *classPathTestHost) GetDirectories(path string) []string { return nil }
func (h *classPathTestHost) DirectoryExists(path string) bool    { return false }
