package nixparser

import (
	"strings"
	"testing"
)

func TestLetInFunctionBody(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ stdenv }:
let
  version = "1.0";
  pname = "hello";
in
stdenv.mkDerivation {
  inherit pname version;
}`)
	t.Log("emitted:\n" + got)
	if !strings.Contains(got, `var version = "1.0"`) {
		t.Errorf("expected var version declaration, got:\n%s", got)
	}
	if !strings.Contains(got, `var pname = "hello"`) {
		t.Errorf("expected var pname declaration, got:\n%s", got)
	}
}

func TestLetNestedChain(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ }:
let
  a = 1;
in
let
  b = 2;
in
a + b`)
	t.Log("emitted:\n" + got)
	if !strings.Contains(got, "var a = 1") {
		t.Errorf("expected var a, got:\n%s", got)
	}
	if !strings.Contains(got, "var b = 2") {
		t.Errorf("expected var b, got:\n%s", got)
	}
}

func TestLetInExpressionPosition(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{
  foo = let x = 1; in x + 1;
}`)
	t.Log("emitted:\n" + got)
	// In expression position, should use IIFE
	if !strings.Contains(got, "var x = 1") {
		t.Errorf("expected var x inside IIFE, got:\n%s", got)
	}
}

func TestLetWithInheritFrom(t *testing.T) {
	t.Parallel()
	got := emitNix(t, `{ src }:
let
  inherit (src) version;
in
version`)
	t.Log("emitted:\n" + got)
	if !strings.Contains(got, "var version = src.version") {
		t.Errorf("expected var version = src.version, got:\n%s", got)
	}
}

func TestLetSimpleFunction(t *testing.T) {
	t.Parallel()
	// Simple function (x: body) with let body
	got := emitNix(t, `x:
let
  y = x + 1;
in
y * 2`)
	t.Log("emitted:\n" + got)
	if !strings.Contains(got, "var y") {
		t.Errorf("expected var y in function body, got:\n%s", got)
	}
}
