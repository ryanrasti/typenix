package e2etest

import (
	"strings"
	"testing"
)

func TestRedisLibType(t *testing.T) {
	p, c := getShared(t)
	// `lib` is a formal — should resolve to Lib (from the class transform on lib/default.nix)
	typ := typeAt(t, p, c, "pkgs/by-name/re/redis/package.nix", "lib,")
	t.Logf("lib type: %s", typ)
	if typ == "any" {
		t.Error("lib should not be any")
	}
}

func TestRedisStdenvType(t *testing.T) {
	p, c := getShared(t)
	typ := typeAt(t, p, c, "pkgs/by-name/re/redis/package.nix", "stdenv,")
	t.Logf("stdenv type: %s", typ)
	if typ == "any" {
		t.Error("stdenv should not be any")
	}
}

func TestRedisMkDerivationResult(t *testing.T) {
	p, c := getShared(t)
	// The whole file is `stdenv.mkDerivation (finalAttrs: { pname = "redis"; ... })`
	// With generic mkDerivation, the result should include pname, version, etc.
	typ := typeAt(t, p, c, "pkgs/by-name/re/redis/package.nix", "pname = \"redis\"")
	t.Logf("pname type: %s", typ)
	if !strings.Contains(typ, "string") {
		t.Errorf("pname should be string, got: %s", typ)
	}
}

func TestRedisIsDarwinUsage(t *testing.T) {
	p, c := getShared(t)
	// `stdenv.hostPlatform.isDarwin` — should be boolean
	typ := typeAt(t, p, c, "pkgs/by-name/re/redis/package.nix", "isDarwin")
	t.Logf("isDarwin type: %s", typ)
	if typ == "any" {
		t.Error("stdenv.hostPlatform.isDarwin should not be any")
	}
}
