package nixparser

import (
	"strings"
	"testing"
)

func TestWithBasic(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ lib }: with lib; [ foo bar ]`)
	t.Log("emitted:\n" + got)
	// foo and bar are NOT in scope — should become (lib as any).foo, (lib as any).bar
	if !strings.Contains(got, "(lib as any).foo") {
		t.Errorf("expected (lib as any).foo, got:\n%s", got)
	}
	if !strings.Contains(got, "(lib as any).bar") {
		t.Errorf("expected (lib as any).bar, got:\n%s", got)
	}
}

func TestWithLexicalWins(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ lib, curl }: with lib; [ curl openssl ]`)
	t.Log("emitted:\n" + got)
	// curl IS in scope (function param) — should stay as bare `curl`
	// openssl is NOT — should become (lib as any).openssl
	if strings.Contains(got, "as any).curl") {
		t.Errorf("curl is in scope, should NOT be (lib as any).curl, got:\n%s", got)
	}
	if !strings.Contains(got, "(lib as any).openssl") {
		t.Errorf("expected (lib as any).openssl, got:\n%s", got)
	}
}

func TestWithLetScope(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ pkgs }:
let
  myThing = 1;
in
with pkgs; [ myThing curl ]`)
	t.Log("emitted:\n" + got)
	// myThing is in scope (let binding) — stays bare
	// curl is NOT — becomes (pkgs as any).curl
	if strings.Contains(got, "as any).myThing") {
		t.Errorf("myThing is in let scope, should NOT be (pkgs as any).myThing, got:\n%s", got)
	}
	if !strings.Contains(got, "(pkgs as any).curl") {
		t.Errorf("expected (pkgs as any).curl, got:\n%s", got)
	}
}

func TestWithNested(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ a, b }: with a; with b; [ x y ]`)
	t.Log("emitted:\n" + got)
	// Inner with (b) should win for unscoped names
	if !strings.Contains(got, "(b as any).x") {
		t.Errorf("expected (b as any).x (inner with wins), got:\n%s", got)
	}
	if !strings.Contains(got, "(b as any).y") {
		t.Errorf("expected (b as any).y (inner with wins), got:\n%s", got)
	}
}

func TestWithInAttrset(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ lib }: { buildInputs = with lib; [ foo bar ]; }`)
	t.Log("emitted:\n" + got)
	if !strings.Contains(got, "(lib as any).foo") {
		t.Errorf("expected (lib as any).foo, got:\n%s", got)
	}
}

func TestWithDoesntLeakOutside(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ lib }:
let
  inner = with lib; [ foo ];
in
bar`)
	t.Log("emitted:\n" + got)
	// `bar` is outside the `with` — should NOT be (lib as any).bar
	if strings.Contains(got, "as any).bar") {
		t.Errorf("bar is outside with scope, should NOT be (lib as any).bar, got:\n%s", got)
	}
	// `foo` inside the with — should be (lib as any).foo
	if !strings.Contains(got, "(lib as any).foo") {
		t.Errorf("expected (lib as any).foo inside with, got:\n%s", got)
	}
}
