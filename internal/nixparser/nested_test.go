package nixparser

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
)

func TestNestedAttrpath(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ foo.a = 1; foo.b = 2; }`)
	t.Log("got:", got)
	if strings.Count(got, "foo") != 1 {
		t.Errorf("expected single foo key, got: %s", got)
	}
	if !strings.Contains(got, "a: 1") || !strings.Contains(got, "b: 2") {
		t.Errorf("expected a: 1, b: 2 inside foo, got: %s", got)
	}
}

func TestNestedAttrpathDeep(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ foo.bar.baz = 1; }`)
	t.Log("got:", got)
	if !strings.Contains(got, "foo") || !strings.Contains(got, "bar") || !strings.Contains(got, "baz: 1") {
		t.Errorf("expected nested foo: { bar: { baz: 1 } }, got: %s", got)
	}
}

func TestNestedAttrpathMixed(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ foo.a = 1; foo.b = 2; bar = 3; }`)
	t.Log("got:", got)
	if strings.Count(got, "foo") != 1 {
		t.Errorf("expected single foo key, got: %s", got)
	}
	if !strings.Contains(got, "bar: 3") {
		t.Errorf("expected bar: 3, got: %s", got)
	}
}

func TestNestedMetaPattern(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ pname = "hello"; version = "1.0"; meta.description = "A package"; meta.license = "MIT"; }`)
	t.Log("got:", got)
	if strings.Count(got, "meta") != 1 {
		t.Errorf("expected single meta key, got: %s", got)
	}
	if !strings.Contains(got, "description") || !strings.Contains(got, "license") {
		t.Errorf("expected description and license inside meta, got: %s", got)
	}
}

func TestSimpleBindingStillWorks(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ pname = "hello"; version = "1.0"; }`)
	t.Log("got:", got)
	if !strings.Contains(got, `pname: "hello"`) || !strings.Contains(got, `version: "1.0"`) {
		t.Errorf("expected simple bindings, got: %s", got)
	}
}

// Deep nested merging: multiple bindings share a 2-level prefix.
func TestNestedDeepMerge(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ a.b.c = 1; a.b.d = 2; a.e = 3; }`)
	t.Log("got:", got)
	// Should produce a single "a" key with "b" merged inside.
	if strings.Count(got, "a:") != 1 {
		t.Errorf("expected single a key, got: %s", got)
	}
	// "b" should appear once, grouping c and d.
	if strings.Count(got, "b:") != 1 {
		t.Errorf("expected single b key inside a, got: %s", got)
	}
	if !strings.Contains(got, "c: 1") || !strings.Contains(got, "d: 2") || !strings.Contains(got, "e: 3") {
		t.Errorf("expected c: 1, d: 2, e: 3, got: %s", got)
	}
}

// Three-level path with single binding — no merging needed.
func TestNestedThreeLevel(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ x.y.z = 42; }`)
	t.Log("got:", got)
	if !strings.Contains(got, "x") || !strings.Contains(got, "y") || !strings.Contains(got, "z: 42") {
		t.Errorf("expected x: { y: { z: 42 } }, got: %s", got)
	}
}

// Inherit alongside nested paths.
func TestNestedWithInherit(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ inherit pname; meta.description = "hi"; meta.license = "MIT"; }`)
	t.Log("got:", got)
	if !strings.Contains(got, "pname") {
		t.Errorf("expected inherited pname, got: %s", got)
	}
	if strings.Count(got, "meta") != 1 {
		t.Errorf("expected single meta key, got: %s", got)
	}
}

// Empty attrset.
func TestEmptyAttrset(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ }`)
	t.Log("got:", got)
	if !strings.Contains(got, "{}") && !strings.Contains(got, "{ }") {
		// Some printers emit {} or { }
		if got != "export default {};" {
			t.Logf("note: empty attrset emitted as: %s", got)
		}
	}
}

// String key in attrpath: { "foo-bar".x = 1; }
func TestNestedStringKey(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ "foo-bar".x = 1; }`)
	t.Log("got:", got)
	// "foo-bar" should become foo_bar (sanitized) with nested x
	if !strings.Contains(got, "x: 1") {
		t.Errorf("expected x: 1, got: %s", got)
	}
}

// Single nested path (no merge needed, but goes through grouped code path).
func TestNestedSinglePath(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ foo.bar = 1; }`)
	t.Log("got:", got)
	if !strings.Contains(got, "foo") || !strings.Contains(got, "bar: 1") {
		t.Errorf("expected foo: { bar: 1 }, got: %s", got)
	}
}

// Many siblings under one parent.
func TestNestedManySiblings(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ meta.a = 1; meta.b = 2; meta.c = 3; meta.d = 4; }`)
	t.Log("got:", got)
	if strings.Count(got, "meta") != 1 {
		t.Errorf("expected single meta key, got: %s", got)
	}
	for _, k := range []string{"a: 1", "b: 2", "c: 3", "d: 4"} {
		if !strings.Contains(got, k) {
			t.Errorf("expected %s, got: %s", k, got)
		}
	}
}

// Ordering: nested bindings interleaved with plain bindings.
func TestNestedOrdering(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ z = 0; meta.a = 1; w = 9; meta.b = 2; }`)
	t.Log("got:", got)
	// z should come before meta, w between z and meta's group, meta merged.
	if strings.Count(got, "meta") != 1 {
		t.Errorf("expected single meta key, got: %s", got)
	}
	// Check ordering: z before meta before... actually insertion order of first occurrence.
	// z appears first, then meta (from meta.a), then w.
	zIdx := strings.Index(got, "z:")
	metaIdx := strings.Index(got, "meta:")
	wIdx := strings.Index(got, "w:")
	if zIdx < 0 || metaIdx < 0 || wIdx < 0 {
		t.Fatalf("expected z, meta, w in output, got: %s", got)
	}
	if !(zIdx < metaIdx && metaIdx < wIdx) {
		t.Errorf("expected z < meta < w order, got z=%d meta=%d w=%d in: %s", zIdx, metaIdx, wIdx, got)
	}
}

// Positions: every node should have valid source positions even with merging.
func TestNestedPositions(t *testing.T) {
	t.Parallel()
	nix := `{ foo.a = 1; foo.b = 2; bar = 3; }`
	sf := ParseNixSourceFile(ast.SourceFileParseOptions{
		FileName: "/test.nix",
		Path:     "/test.nix",
	}, nix)

	sourceLen := len(nix)
	var bad []string
	walkAll(sf.AsNode(), func(node *ast.Node, depth int) {
		if node.Kind == ast.KindEndOfFile {
			return
		}
		pos := node.Loc.Pos()
		end := node.Loc.End()
		if pos == end && pos >= 0 {
			bad = append(bad, node.Kind.String()+" zero-width")
		}
		if pos < 0 || end < 0 || pos > sourceLen || end > sourceLen {
			bad = append(bad, node.Kind.String()+" out-of-range")
		}
	})
	if len(bad) > 0 {
		t.Errorf("bad positions: %v", bad)
	}
}

// Real-world pattern: _module.args.x and _module.args.y should merge.
func TestNestedModuleArgs(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ _module.args.testName = "foo"; _module.args.enableAutologin = true; }`)
	t.Log("got:", got)
	if strings.Count(got, "_module") != 1 {
		t.Errorf("expected single _module key, got: %s", got)
	}
	if strings.Count(got, "args") != 1 {
		t.Errorf("expected single args key inside _module, got: %s", got)
	}
	if !strings.Contains(got, "testName") || !strings.Contains(got, "enableAutologin") {
		t.Errorf("expected both testName and enableAutologin, got: %s", got)
	}
}

// Let bindings with dotted attrpaths should also merge.
func TestNestedLetBindings(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `let cfg.x = 1; cfg.y = 2; in cfg`)
	t.Log("got:", got)
	if strings.Count(got, "cfg") > 2 { // once in let, once in return
		t.Errorf("expected cfg defined once with merged value, got: %s", got)
	}
	if !strings.Contains(got, "x: 1") || !strings.Contains(got, "y: 2") {
		t.Errorf("expected x: 1, y: 2 inside cfg, got: %s", got)
	}
}

// Real-world pattern from nixpkgs: passthru with nested tests.
func TestNestedPassthru(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{
    passthru.tests.smoke = 1;
    passthru.tests.integration = 2;
    passthru.updateScript = "foo";
  }`)
	t.Log("got:", got)
	if strings.Count(got, "passthru") != 1 {
		t.Errorf("expected single passthru key, got: %s", got)
	}
	if !strings.Contains(got, "smoke: 1") || !strings.Contains(got, "integration: 2") {
		t.Errorf("expected smoke and integration tests, got: %s", got)
	}
	if !strings.Contains(got, `updateScript: "foo"`) {
		t.Errorf("expected updateScript, got: %s", got)
	}
}
