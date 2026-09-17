package nixparser

import (
	"slices"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/diagnostics"
)

func rawConfig(sigs map[string]any) any {
	return map[string]any{"typenix": map[string]any{"signatures": sigs}}
}

func TestSignatureForMatchesGlob(t *testing.T) {
	t.Parallel()
	raw := rawConfig(map[string]any{"nix/nixos/**/*.nix": "NixosModule"})
	got, err := SignatureFor(raw, "/repo", "/repo/nix/nixos/ollama.nix", true)
	if err != nil || got != "NixosModule" {
		t.Errorf("want NixosModule, got %q err %v", got, err)
	}
}

func TestSignatureForNoMatchIsEmpty(t *testing.T) {
	t.Parallel()
	raw := rawConfig(map[string]any{"nix/nixos/**/*.nix": "NixosModule"})
	got, err := SignatureFor(raw, "/repo", "/repo/nix/home/tmux.nix", true)
	if err != nil || got != "" {
		t.Errorf("want no signature, got %q err %v", got, err)
	}
}

func TestSignatureForLongestPatternWins(t *testing.T) {
	t.Parallel()
	// JSON objects are unordered in Go maps; the implementation must sort keys
	// so the winner is deterministic. Longest pattern first is the documented rule.
	raw := rawConfig(map[string]any{
		"nix/nixos/**/*.nix":    "NixosModule",
		"nix/nixos/special.nix": "SpecialModule",
	})
	got, _ := SignatureFor(raw, "/repo", "/repo/nix/nixos/special.nix", true)
	if got != "SpecialModule" {
		t.Errorf("more specific pattern must win, got %q", got)
	}
}

func TestSignatureForNoBlockIsEmpty(t *testing.T) {
	t.Parallel()
	got, err := SignatureFor(map[string]any{"compilerOptions": map[string]any{}}, "/repo", "/repo/a.nix", true)
	if err != nil || got != "" {
		t.Errorf("no typenix block must mean no signature, got %q err %v", got, err)
	}
}

// expectDiagnostic asserts d carries the given code and message args, so a
// malformed block is reported as the mistyped option it is, not as something
// vaguer. String() is only used to print a failure.
func expectDiagnostic(t *testing.T, d *ast.Diagnostic, code int32, args ...string) {
	t.Helper()
	if d == nil {
		t.Fatalf("expected a TS%d diagnostic, got none", code)
	}
	if d.Code() != code || !slices.Equal(d.MessageArgs(), args) {
		t.Errorf("expected TS%d with args %q, got TS%d with args %q: %s", code, args, d.Code(), d.MessageArgs(), d.String())
	}
}

func TestSignatureForMalformedBlockErrors(t *testing.T) {
	t.Parallel()
	requiresType := diagnostics.Compiler_option_0_requires_a_value_of_type_1.Code()

	_, d := SignatureFor(map[string]any{"typenix": "NixosModule"}, "/repo", "/repo/a.nix", true)
	expectDiagnostic(t, d, requiresType, "typenix", "object")

	_, d = SignatureFor(map[string]any{"typenix": map[string]any{"signatures": "NixosModule"}}, "/repo", "/repo/a.nix", true)
	expectDiagnostic(t, d, requiresType, "typenix.signatures", "object")

	_, d = SignatureFor(rawConfig(map[string]any{"nix/**/*.nix": 42}), "/repo", "/repo/a.nix", true)
	expectDiagnostic(t, d, requiresType, `typenix.signatures["nix/**/*.nix"]`, "string")
}

// A glob ending in `**` is rejected by `include` with TS5010; the signatures
// block must say the same thing rather than silently matching nothing.
func TestSignatureForTrailingRecursiveWildcardErrors(t *testing.T) {
	t.Parallel()
	raw := rawConfig(map[string]any{"nix/nixos/**": "NixosModule"})
	got, d := SignatureFor(raw, "/repo", "/repo/nix/nixos/ollama.nix", true)
	if got != "" {
		t.Errorf("a rejected pattern must not match, got %q", got)
	}
	expectDiagnostic(t, d, diagnostics.File_specification_cannot_end_in_a_recursive_directory_wildcard_Asterisk_Asterisk_Colon_0.Code(), "nix/nixos/**")

	// Reported even when a longer, valid glob would have claimed the file:
	// validation runs over the whole block, not just the patterns tried.
	raw = rawConfig(map[string]any{"nix/nixos/**": "NixosModule", "nix/nixos/ollama.nix": "Special"})
	got, d = SignatureFor(raw, "/repo", "/repo/nix/nixos/ollama.nix", true)
	if got != "" {
		t.Errorf("a block with a rejected pattern must not apply, got %q", got)
	}
	expectDiagnostic(t, d, diagnostics.File_specification_cannot_end_in_a_recursive_directory_wildcard_Asterisk_Asterisk_Colon_0.Code(), "nix/nixos/**")
}
