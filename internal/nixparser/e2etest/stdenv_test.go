package e2etest

import (
	"strings"
	"testing"
)

func TestExtendDerivationTyped(t *testing.T) {
	p, c := getShared(t)
	typ := typeAt(t, p, c, "lib/customisation.nix", "extendDerivation =")
	t.Logf("extendDerivation type: %s", typ)
	if typ == "any" {
		t.Error("extendDerivation should not be any")
	}
}

func TestMkDerivationInternal(t *testing.T) {
	p, c := getShared(t)
	typ := typeAt(t, p, c, "pkgs/stdenv/generic/make-derivation.nix", "mkDerivation = fnOrAttrs")
	t.Logf("mkDerivation (internal) type: %s", typ)
	if typ == "any" {
		t.Error("mkDerivation inside make-derivation.nix should not be any")
	}
}

func TestStdenvMkDerivationType(t *testing.T) {
	p, c := getShared(t)
	typ := typeAt(t, p, c, "pkgs/stdenv/generic/default.nix", "mkDerivation = mkDerivationFromStdenv")
	t.Logf("mkDerivation type: %s", typ)
	if typ == "any" {
		t.Error("mkDerivation should not be any")
	}
	if !strings.Contains(typ, "Derivation") || !strings.Contains(typ, "DerivationArgs") {
		t.Errorf("expected generic mkDerivation signature, got: %s", typ)
	}
}

func TestStdenvPlatformBooleans(t *testing.T) {
	p, c := getShared(t)
	// isDarwin comes from `inherit (hostPlatform) isDarwin` — should be boolean
	assertTypeContains(t, p, c, "pkgs/stdenv/generic/default.nix", "isDarwin\n", "boolean")
}
