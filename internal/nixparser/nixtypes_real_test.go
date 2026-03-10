package nixparser

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExtractRealLibStrings(t *testing.T) {
	t.Parallel()
	source := readNixpkgsLib(t, "strings.nix")
	sigs := ExtractDocTypeSignatures(source)
	t.Logf("Found %d type signatures in lib/strings.nix", len(sigs))
	for _, sig := range sigs {
		t.Logf("  %s: %s", sig.Name, sig.ToTypeScript())
	}
	if len(sigs) < 50 {
		t.Errorf("expected at least 50 signatures, got %d", len(sigs))
	}
}

func TestExtractRealLibLists(t *testing.T) {
	t.Parallel()
	source := readNixpkgsLib(t, "lists.nix")
	sigs := ExtractDocTypeSignatures(source)
	t.Logf("Found %d type signatures in lib/lists.nix", len(sigs))
	for _, sig := range sigs {
		t.Logf("  %s: %s", sig.Name, sig.ToTypeScript())
	}
	if len(sigs) < 30 {
		t.Errorf("expected at least 30 signatures, got %d", len(sigs))
	}
}

func TestExtractRealLibAttrsets(t *testing.T) {
	t.Parallel()
	source := readNixpkgsLib(t, "attrsets.nix")
	sigs := ExtractDocTypeSignatures(source)
	t.Logf("Found %d type signatures in lib/attrsets.nix", len(sigs))
	for _, sig := range sigs {
		t.Logf("  %s: %s", sig.Name, sig.ToTypeScript())
	}
	if len(sigs) < 30 {
		t.Errorf("expected at least 30 signatures, got %d", len(sigs))
	}
}

func TestExtractRealLibTrivial(t *testing.T) {
	t.Parallel()
	source := readNixpkgsLib(t, "trivial.nix")
	sigs := ExtractDocTypeSignatures(source)
	t.Logf("Found %d type signatures in lib/trivial.nix", len(sigs))
	for _, sig := range sigs {
		t.Logf("  %s: %s", sig.Name, sig.ToTypeScript())
	}
	if len(sigs) < 20 {
		t.Errorf("expected at least 20 signatures, got %d", len(sigs))
	}
}

func TestExtractAllLibFiles(t *testing.T) {
	t.Parallel()
	libDir := findNixpkgsLib(t)
	entries, err := os.ReadDir(libDir)
	if err != nil {
		t.Skip("cannot read lib dir:", err)
	}

	total := 0
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".nix" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(libDir, e.Name()))
		if err != nil {
			continue
		}
		sigs := ExtractDocTypeSignatures(string(data))
		if len(sigs) > 0 {
			t.Logf("  %s: %d signatures", e.Name(), len(sigs))
		}
		total += len(sigs)
	}
	t.Logf("Total: %d type signatures across lib/*.nix", total)
	if total < 200 {
		t.Errorf("expected at least 200 total signatures, got %d", total)
	}
}

func readNixpkgsLib(t *testing.T, name string) string {
	t.Helper()
	libDir := findNixpkgsLib(t)
	data, err := os.ReadFile(filepath.Join(libDir, name))
	if err != nil {
		t.Skip("cannot read", name, ":", err)
	}
	return string(data)
}

func findNixpkgsLib(t *testing.T) string {
	t.Helper()
	// Try relative to the test file location
	candidates := []string{
		"../../../../nixpkgs/lib",
		"../../../nixpkgs/lib",
		"/home/ryan/src2/nixpkgs/lib",
	}
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "strings.nix")); err == nil {
			return c
		}
	}
	t.Skip("nixpkgs lib directory not found")
	return ""
}
