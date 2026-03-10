package nixparser

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/printer"
	"github.com/microsoft/typescript-go/internal/testutil/parsetestutil"
)

func emitNix(t *testing.T, nixSource string) string {
	t.Helper()
	opts := ast.SourceFileParseOptions{FileName: "/test.nix", Path: "/test.nix"}
	file := ParseNixSourceFile(opts, nixSource)

	parsetestutil.MarkSyntheticRecursive(file.AsNode())

	p := printer.NewPrinter(
		printer.PrinterOptions{NewLine: core.NewLineKindLF},
		printer.PrintHandlers{},
		nil,
	)
	text := p.EmitSourceFile(file)
	return strings.TrimSpace(text)
}

func TestSimpleAttrset(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ pname = "hello"; version = "1.0"; }`)
	t.Log("got:", got)
	if !strings.Contains(got, `pname`) || !strings.Contains(got, `"hello"`) {
		t.Errorf("expected pname = hello, got: %s", got)
	}
	if !strings.Contains(got, `version`) || !strings.Contains(got, `"1.0"`) {
		t.Errorf("expected version = 1.0, got: %s", got)
	}
}

func TestSimpleFunction(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `x: x + 1`)
	t.Log("got:", got)
	if !strings.Contains(got, "=>") {
		t.Errorf("expected arrow function, got: %s", got)
	}
}

func TestPatternFunction(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ a, b ? 1 }: a + b`)
	t.Log("got:", got)
	if !strings.Contains(got, "a") && !strings.Contains(got, "b") {
		t.Errorf("expected destructured params, got: %s", got)
	}
}

func TestLetExpression(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `let x = 1; in x + 2`)
	t.Log("got:", got)
	// v0: just emits the body
	if !strings.Contains(got, "x + 2") {
		t.Errorf("expected body expression x + 2, got: %s", got)
	}
}

func TestIfExpression(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `if true then 1 else 2`)
	t.Log("got:", got)
	if !strings.Contains(got, "?") || !strings.Contains(got, ":") {
		t.Errorf("expected ternary, got: %s", got)
	}
}

func TestApplyExpression(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `f x`)
	t.Log("got:", got)
	if !strings.Contains(got, "f(x)") {
		t.Errorf("expected f(x), got: %s", got)
	}
}

func TestSelectExpression(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `a.b.c`)
	t.Log("got:", got)
	if !strings.Contains(got, "a.b.c") {
		t.Errorf("expected a.b.c, got: %s", got)
	}
}

func TestBinaryOps(t *testing.T) {
	t.Parallel()

	tests := []struct {
		nix      string
		contains string
	}{
		{`1 + 2`, `1 + 2`},
		{`a && b`, `a && b`},
		{`a || b`, `a || b`},
		{`a == b`, `a === b`},
		{`a != b`, `a !== b`},
	}

	for _, tt := range tests {
		got := emitNix(t, tt.nix)
		if !strings.Contains(got, tt.contains) {
			t.Errorf("nix %q: expected %q in output, got: %s", tt.nix, tt.contains, got)
		}
	}
}

func TestListExpression(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `[ 1 2 3 ]`)
	t.Log("got:", got)
	if !strings.Contains(got, "[") || !strings.Contains(got, "1") {
		t.Errorf("expected array literal, got: %s", got)
	}
}

func TestAttrsetMerge(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `a // b`)
	t.Log("got:", got)
	if !strings.Contains(got, "...a") || !strings.Contains(got, "...b") {
		t.Errorf("expected spread merge, got: %s", got)
	}
}

func TestListConcat(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `a ++ b`)
	t.Log("got:", got)
	if !strings.Contains(got, "...a") || !strings.Contains(got, "...b") {
		t.Errorf("expected spread concat, got: %s", got)
	}
}

func TestHasAttr(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `a ? b`)
	t.Log("got:", got)
	if !strings.Contains(got, `"b"`) && !strings.Contains(got, "in") {
		t.Errorf("expected 'in' check, got: %s", got)
	}
}

func TestNullTrueFalse(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `[ true false null ]`)
	t.Log("got:", got)
	if !strings.Contains(got, "true") || !strings.Contains(got, "false") || !strings.Contains(got, "null") {
		t.Errorf("expected true/false/null, got: %s", got)
	}
}

func TestMkDerivationPattern(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ stdenv }: stdenv.mkDerivation { pname = "hello"; version = "1.0"; }`)
	t.Log("got:", got)
	if !strings.Contains(got, "stdenv") || !strings.Contains(got, "mkDerivation") {
		t.Errorf("expected mkDerivation call pattern, got: %s", got)
	}
	if !strings.Contains(got, `"hello"`) {
		t.Errorf("expected pname hello, got: %s", got)
	}
}
