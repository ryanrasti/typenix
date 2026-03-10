package e2etest

import (
	"strings"
	"testing"
)

// Known files with errors — tracked so new regressions are caught.
var knownErrorFiles = map[string]bool{
	"lib/tests/misc.nix":                true, // 29 errors: derivation coercion, __toString, etc.
	"lib/generators.nix":                true, // 3 errors: TS2345
	"lib/fileset/internal.nix":          true, // 2 errors: TS2339
	"lib/meta.nix":                      true, // 1 error: TS2345
	"nixos/modules/module-list.nix":     true, // 1 error: TS2590 (expression too complex)
	"flake.nix":                         true, // 1 error: TS2551
	"pkgs/tools/security/pass/default.nix": true, // 1 error: TS2339
	"pkgs/top-level/release-cross.nix":  true, // 2 errors: TS2339, TS2551
}

// TestNoNewErrors asserts that only known files have type errors.
// If a previously clean file gets errors, the test fails.
// If a known error file becomes clean, remove it from the allowlist.
func TestNoNewErrors(t *testing.T) {
	p, _ := getShared(t)
	seenErrorFiles := map[string]bool{}
	for _, sf := range p.GetSourceFiles() {
		if !strings.HasSuffix(sf.FileName(), ".nix") {
			continue
		}
		diags := p.GetSemanticDiagnostics(t.Context(), sf)
		if len(diags) == 0 {
			continue
		}

		// Extract short path
		idx := strings.Index(sf.FileName(), "nixpkgs/")
		name := sf.FileName()
		if idx >= 0 {
			name = sf.FileName()[idx+len("nixpkgs/"):]
		}

		if knownErrorFiles[name] {
			seenErrorFiles[name] = true
			t.Logf("%s: %d errors (known)", name, len(diags))
			continue
		}

		for _, d := range diags {
			t.Errorf("NEW error in %s: TS%d at %d", name, d.Code(), d.Loc().Pos())
		}
	}

	// Check if any known error files are now clean (allowlist can be tightened)
	for name := range knownErrorFiles {
		if !seenErrorFiles[name] {
			t.Logf("%s: no errors (can remove from knownErrorFiles)", name)
		}
	}
}
