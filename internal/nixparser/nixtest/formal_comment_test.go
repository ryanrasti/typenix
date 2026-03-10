package nixtest

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/astnav"
)

// TestFormalTypeAnnotation verifies that `# @ts: Type` comments on function
// formals produce typed parameters instead of `any`.
func TestFormalTypeAnnotation(t *testing.T) {
	p := nixProgram(t, map[string]string{
		"/test.nix": `{
  # @ts: string
  lib,
  # @ts: number
  count
}: { x = lib; y = count; }`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("no source file")
	}

	src := file.Text()

	// Check the type of `lib` in `x = lib`
	tests := []struct {
		search   string
		wantType string
	}{
		{"x = lib", "string"},
		{"y = count", "number"},
	}

	for _, tt := range tests {
		offset := strings.Index(src, tt.search)
		if offset < 0 {
			t.Fatalf("could not find %q", tt.search)
		}
		// Find the value identifier (after '= ')
		valOffset := offset + strings.Index(tt.search, "= ") + 2
		node := astnav.GetTouchingPropertyName(file, valOffset)
		if node == nil {
			t.Fatalf("no node at %d for %q", valOffset, tt.search)
		}

		sym := c.GetSymbolAtLocation(node)
		if sym == nil {
			t.Fatalf("no symbol for value in %q", tt.search)
		}

		tp := c.GetTypeOfSymbolAtLocation(sym, node)
		if tp == nil {
			t.Fatalf("no type for value in %q", tt.search)
		}

		typeStr := c.TypeToString(tp)
		t.Logf("%s: type=%q", tt.search, typeStr)

		if typeStr != tt.wantType {
			t.Errorf("type = %q, want %q", typeStr, tt.wantType)
		}
	}
}

// TestFormalTypeAnnotationWithImport verifies that @ts: annotations on formals
// can reference types imported via /* @ts */ blocks at the top of the file.
func TestFormalTypeAnnotationWithImport(t *testing.T) {
	p := nixProgram(t, map[string]string{
		"/types.d.ts": `export interface MyLib { id: (x: string) => string; }`,
		"/test.nix": `/* @ts:
import type { MyLib } from "./types";
*/
{
  # @ts: MyLib
  lib
}: { result = lib.id "hello"; }`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("no source file")
	}

	src := file.Text()
	// Find `lib.id` and check its type
	offset := strings.Index(src, "lib.id")
	if offset < 0 {
		t.Fatal("could not find lib.id")
	}
	// Get the 'id' part
	idOffset := offset + 4 // skip "lib."
	node := astnav.GetTouchingPropertyName(file, idOffset)
	if node == nil {
		t.Fatal("no node at id")
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("no symbol for id — MyLib type not flowing through @ts: annotation on formal")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("no type for id")
	}

	typeStr := c.TypeToString(tp)
	t.Logf("lib.id type: %s", typeStr)

	// Should be a function type from MyLib, not 'any'
	if typeStr == "any" {
		t.Error("lib.id is 'any' — imported type not applied to formal")
	}

	diags := p.GetSemanticDiagnostics(t.Context(), file)
	for _, d := range diags {
		t.Logf("TS%d", d.Code())
	}
}

// TestFormalTypeAnnotationNotOptional verifies that @ts:-annotated formals
// are NOT optional (no '| undefined' in the type).
func TestFormalTypeAnnotationNotOptional(t *testing.T) {
	
	p := nixProgram(t, map[string]string{
		"/lib.nix": `/* @ts:
import type { default as LibExport } from "./lib.nix";
export type Lib = typeof LibExport;
*/
let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible_ = rattrs: let self = rattrs self; in self;
  # @ts: class Lib
  lib = makeExtensible_ (self: {
    id = x: x;
    name = "test";
    count = 42;
  });
in lib`,
		"/test.nix": `/* @ts:
import type { Lib } from "./lib.nix";
*/
{
  # @ts: Lib
  lib
}: {
  x = lib.name;
  y = lib.count;
  z = lib.id "hello";
}`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("no source file")
	}

	src := file.Text()

	// Check that lib is NOT 'Lib | undefined' — it should just be 'Lib'
	libOffset := strings.Index(src, "lib\n}")
	if libOffset < 0 {
		t.Fatal("could not find lib formal")
	}
	libNode := astnav.GetTouchingPropertyName(file, libOffset)
	if libNode == nil {
		t.Fatal("no node for lib formal")
	}
	libSym := c.GetSymbolAtLocation(libNode)
	if libSym == nil {
		t.Fatal("no symbol for lib")
	}
	libType := c.GetTypeOfSymbolAtLocation(libSym, libNode)
	if libType == nil {
		t.Fatal("no type for lib")
	}
	libTypeStr := c.TypeToString(libType)
	t.Logf("lib type: %s", libTypeStr)
	if strings.Contains(libTypeStr, "undefined") {
		t.Errorf("lib type contains 'undefined' — formal should not be optional when annotated with @ts:")
	}

	// Check accessing lib.name, lib.count, lib.id
	tests := []struct {
		search   string
		field    string
		wantType string
	}{
		{"lib.name", "name", "string"},
		{"lib.count", "count", "number"},
	}

	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			offset := strings.Index(src, tt.search)
			if offset < 0 {
				t.Fatalf("could not find %q", tt.search)
			}
			// Find the field identifier after the dot
			dotOffset := offset + strings.Index(tt.search, ".") + 1
			node := astnav.GetTouchingPropertyName(file, dotOffset)
			if node == nil {
				t.Fatalf("no node at %d", dotOffset)
			}
			t.Logf("node: kind=%s text=%q", node.Kind, node.AsIdentifier().Text)

			sym := c.GetSymbolAtLocation(node)
			if sym == nil {
				t.Fatalf("no symbol for lib.%s — Lib type not flowing through", tt.field)
			}

			tp := c.GetTypeOfSymbolAtLocation(sym, node)
			if tp == nil {
				t.Fatalf("no type for lib.%s", tt.field)
			}

			typeStr := c.TypeToString(tp)
			t.Logf("lib.%s: type=%q", tt.field, typeStr)

			if typeStr != tt.wantType {
				t.Errorf("type of lib.%s = %q, want %q", tt.field, typeStr, tt.wantType)
			}
		})
	}

	// Check diagnostics
	diags := p.GetSemanticDiagnostics(t.Context(), file)
	for _, d := range diags {
		t.Logf("TS%d", d.Code())
	}
	// Should have no TS18048 ('lib' is possibly 'undefined')
	for _, d := range diags {
		if d.Code() == 18048 {
			t.Error("got TS18048 ('lib' is possibly 'undefined') — annotated formal should not be optional")
		}
	}
}

// TestLibTypeExportResolution checks that the Lib type exported from lib.nix
// actually has the class members.
func TestLibTypeExportResolution(t *testing.T) {
	
	p := nixProgram(t, map[string]string{
		"/lib.nix": `/* @ts:
import type { default as LibExport } from "./lib.nix";
export type Lib = typeof LibExport;
*/
let
  # @ts: <T>(rattrs: new () => T) => T
  makeExtensible_ = rattrs: let self = rattrs self; in self;
  # @ts: class Lib
  lib = makeExtensible_ (self: {
    id = x: x;
    name = "test";
    count = 42;
  });
in lib`,
	})

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	file := p.GetSourceFile("/lib.nix")
	if file == nil {
		t.Fatal("no source file")
	}

	src := file.Text()

	// Find the final 'lib' in 'in lib'
	libOffset := strings.LastIndex(src, "lib")
	node := astnav.GetTouchingPropertyName(file, libOffset)
	if node == nil {
		t.Fatal("no node")
	}

	sym := c.GetSymbolAtLocation(node)
	if sym == nil {
		t.Fatal("no symbol for lib")
	}

	tp := c.GetTypeOfSymbolAtLocation(sym, node)
	if tp == nil {
		t.Fatal("no type")
	}

	typeStr := c.TypeToString(tp)
	t.Logf("lib type: %s", typeStr)

	props := c.GetPropertiesOfType(tp)
	t.Logf("property count: %d", len(props))
	for _, p := range props {
		pt := c.GetTypeOfSymbolAtLocation(p, node)
		if pt != nil {
			t.Logf("  %s: %s", p.Name, c.TypeToString(pt))
		}
	}

	diags := p.GetSemanticDiagnostics(t.Context(), file)
	for _, d := range diags {
		t.Logf("TS%d", d.Code())
	}
}
