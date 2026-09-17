package nixparser

import (
	"cmp"
	"slices"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/collections"
	"github.com/microsoft/typescript-go/internal/diagnostics"
	"github.com/microsoft/typescript-go/internal/vfs"
)

// SignatureFor reads the optional `typenix.signatures` block of a raw tsconfig
// and returns the signature type name for fileName, or "" when no glob matches.
//
// The block maps tsconfig-style include globs (relative to the config file's
// directory) to a type name that is applied to the file's top-level lambda as
// if `# @ts: <name>` were written above its formals. Globs are matched with the
// same matcher `include` uses, so `**` and `*` mean what they mean there.
//
// Patterns are tried longest first so a more specific glob beats a broader one
// regardless of JSON object order, which Go does not preserve.
//
// A malformed block comes back as a compiler diagnostic ready to publish:
// TS5024 for a mistyped value, or TS5010 for a glob `include` would reject
// too (one ending in `**`). Silence would leave the user wondering why the
// signature never applied.
func SignatureFor(raw any, configDir string, fileName string, caseSensitive bool) (string, *ast.Diagnostic) {
	top, ok := asStringMap(raw)
	if !ok {
		return "", nil
	}
	block, ok := top["typenix"]
	if !ok || block == nil {
		return "", nil
	}
	blockMap, ok := asStringMap(block)
	if !ok {
		return "", ast.NewCompilerDiagnostic(diagnostics.Compiler_option_0_requires_a_value_of_type_1, "typenix", "object")
	}
	sigsAny, ok := blockMap["signatures"]
	if !ok || sigsAny == nil {
		return "", nil
	}
	sigs, ok := asStringMap(sigsAny)
	if !ok {
		return "", ast.NewCompilerDiagnostic(diagnostics.Compiler_option_0_requires_a_value_of_type_1, "typenix.signatures", "object")
	}

	// Every entry is validated before any matching so a bad one is reported
	// for whichever file comes first, not only for files no other glob claims.
	patterns := make([]string, 0, len(sigs))
	regexByPattern := make(map[string]string, len(sigs))
	for pattern, name := range sigs {
		if _, isString := name.(string); !isString {
			return "", ast.NewCompilerDiagnostic(diagnostics.Compiler_option_0_requires_a_value_of_type_1, `typenix.signatures["`+pattern+`"]`, "string")
		}
		// The single-spec form, not GetRegularExpressionForWildcard: that one
		// wraps a rejected spec as `^(())$`, a regex that only matches the
		// empty string, and never returns "". This one returns "" exactly when
		// the files matcher rejects the spec, i.e. its last component is `**`.
		regexText := vfs.GetPatternFromSpec(pattern, configDir, vfs.UsageFiles)
		if regexText == "" {
			return "", ast.NewCompilerDiagnostic(diagnostics.File_specification_cannot_end_in_a_recursive_directory_wildcard_Asterisk_Asterisk_Colon_0, pattern)
		}
		regexByPattern[pattern] = regexText
		patterns = append(patterns, pattern)
	}
	slices.SortFunc(patterns, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b))
	})

	for _, pattern := range patterns {
		re := vfs.GetRegexFromPattern(regexByPattern[pattern], caseSensitive)
		if matched, _ := re.MatchString(fileName); matched {
			return sigs[pattern].(string), nil
		}
	}
	return "", nil
}

// asStringMap normalizes a JSON object value into a plain map[string]any.
//
// tsconfig's real parser (tsoptions) represents JSON objects in
// ParsedCommandLine.Raw as *collections.OrderedMap[string, any], not
// map[string]any - order matters elsewhere in tsoptions, so it doesn't decode
// straight to a Go map. Unit tests for this package build raw config by hand
// as plain map[string]any, since object order plays no part in glob matching.
// Both are accepted so the two never drift.
func asStringMap(v any) (map[string]any, bool) {
	switch m := v.(type) {
	case map[string]any:
		return m, true
	case *collections.OrderedMap[string, any]:
		if m == nil {
			return nil, false
		}
		result := make(map[string]any, m.Size())
		for key, value := range m.Entries() {
			result[key] = value
		}
		return result, true
	default:
		return nil, false
	}
}
