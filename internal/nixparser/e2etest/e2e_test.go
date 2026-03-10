// Package e2etest runs type-checking tests against real nixpkgs files
// from the _submodules/nixpkgs submodule.
package e2etest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/vfs/osvfs"
)

// nixpkgsRoot returns the absolute path to _submodules/nixpkgs.
func nixpkgsRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
	np := filepath.Join(root, "_submodules", "nixpkgs")
	if _, err := os.Stat(filepath.Join(np, "tsconfig.json")); err != nil {
		t.Skipf("nixpkgs submodule not available: %v", err)
	}
	return np
}

// Shared program + checker, loaded once for all tests.
var (
	sharedProgram *compiler.Program
	sharedChecker *checker.Checker
	sharedOnce    sync.Once
	sharedNP      string
	sharedErr     string
)

func getShared(t *testing.T) (*compiler.Program, *checker.Checker) {
	t.Helper()
	sharedOnce.Do(func() {
		np := nixpkgsRoot(t)
		sharedNP = np

		fs := osvfs.FS()
		fs = bundled.WrapFS(fs)

		host := compiler.NewCompilerHost(np, fs, bundled.LibPath(), nil, nil)
		parsed, errs := tsoptions.GetParsedCommandLineOfConfigFile(
			filepath.Join(np, "tsconfig.json"),
			&core.CompilerOptions{},
			nil, host, nil,
		)
		if len(errs) > 0 {
			sharedErr = "config parse error"
			return
		}

		sharedProgram = compiler.NewProgram(compiler.ProgramOptions{Config: parsed, Host: host})
		sharedProgram.BindSourceFiles()

		c, done := sharedProgram.GetTypeChecker(nil)
		_ = done // keep checker alive for all tests
		sharedChecker = c
	})
	if sharedErr != "" {
		t.Fatalf("failed to load nixpkgs program: %s", sharedErr)
	}
	if sharedProgram == nil {
		t.Fatal("nixpkgs program not loaded")
	}
	return sharedProgram, sharedChecker
}

// findFile finds a source file by suffix match.
func findFile(t *testing.T, p *compiler.Program, suffix string) *ast.SourceFile {
	t.Helper()
	for _, sf := range p.GetSourceFiles() {
		if strings.HasSuffix(sf.FileName(), suffix) {
			return sf
		}
	}
	t.Fatalf("could not find source file matching %q", suffix)
	return nil
}

// typeAt returns the type string at the first occurrence of search in the file.
func typeAt(t *testing.T, p *compiler.Program, c *checker.Checker, fileSuffix string, search string) string {
	t.Helper()
	file := findFile(t, p, fileSuffix)
	idx := strings.Index(file.Text(), search)
	if idx < 0 {
		t.Fatalf("could not find %q in %s", search, fileSuffix)
	}

	node := astnav.GetTouchingToken(file, idx)
	if node == nil {
		t.Fatalf("no token at %q in %s", search, fileSuffix)
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil && node.Parent != nil {
		sym = c.GetSymbolAtLocation(node.Parent)
	}
	if sym == nil {
		t.Fatalf("no symbol at %q in %s (node kind=%s)", search, fileSuffix, node.Kind)
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	return c.TypeToString(tp)
}

// assertNoErrors checks that a file has zero diagnostic errors.
func assertNoErrors(t *testing.T, p *compiler.Program, fileSuffix string) {
	t.Helper()
	file := findFile(t, p, fileSuffix)
	diags := p.GetSemanticDiagnostics(t.Context(), file)
	if len(diags) > 0 {
		for _, d := range diags {
			t.Errorf("TS%d at %d: %v", d.Code(), d.Loc().Pos(), d.MessageArgs())
		}
	}
}

// assertTypeContains checks that the type string contains expected substrings.
func assertTypeContains(t *testing.T, p *compiler.Program, c *checker.Checker, fileSuffix string, search string, expected ...string) {
	t.Helper()
	typeStr := typeAt(t, p, c, fileSuffix, search)
	for _, exp := range expected {
		if !strings.Contains(typeStr, exp) {
			t.Errorf("type at %q in %s:\n  got: %s\n  expected to contain: %s", search, fileSuffix, typeStr, exp)
		}
	}
}
