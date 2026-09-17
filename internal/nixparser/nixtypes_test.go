package nixparser

import (
	"testing"
	"time"
)

// --- ParseNixTypeSignature tests ---

func TestParseSimpleUnary(t *testing.T) {
	t.Parallel()
	// id :: a -> a
	sig := ParseNixTypeSignature("id :: a -> a")
	if sig == nil {
		t.Fatal("expected signature, got nil")
	}
	if sig.Name != "id" {
		t.Errorf("expected name 'id', got %q", sig.Name)
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "<A>(a: A) => A" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseStringToString(t *testing.T) {
	t.Parallel()
	// trim :: String -> String
	sig := ParseNixTypeSignature("trim :: String -> String")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "(a: string) => string" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseBinaryFunction(t *testing.T) {
	t.Parallel()
	// concatStringsSep :: String -> [String] -> String
	sig := ParseNixTypeSignature("concatStringsSep :: String -> [String] -> String")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	// Curried: (a: string) => (b: string[]) => string
	if ts != "(a: string) => (b: string[]) => string" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseHigherOrder(t *testing.T) {
	t.Parallel()
	// concatMapStrings :: (a -> String) -> [a] -> String
	sig := ParseNixTypeSignature("concatMapStrings :: (a -> String) -> [a] -> String")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "<A>(a: (a: A) => string) => (b: A[]) => string" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseListReturn(t *testing.T) {
	t.Parallel()
	// optional :: Bool -> a -> [a]
	sig := ParseNixTypeSignature("optional :: Bool -> a -> [a]")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "<A>(a: boolean) => (b: A) => A[]" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseAttrSet(t *testing.T) {
	t.Parallel()
	// mergeAttrs :: AttrSet -> AttrSet -> AttrSet
	sig := ParseNixTypeSignature("mergeAttrs :: AttrSet -> AttrSet -> AttrSet")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "(a: Record<string, any>) => (b: Record<string, any>) => Record<string, any>" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseUnion(t *testing.T) {
	t.Parallel()
	// defaultTo :: a -> (b | Null) -> (b | a)
	sig := ParseNixTypeSignature("defaultTo :: a -> (b | Null) -> (b | a)")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "<A, B>(a: A) => (b: B | null) => B | A" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseRecordType(t *testing.T) {
	t.Parallel()
	// nameValuePair :: String -> a -> { name :: String; value :: a; }
	sig := ParseNixTypeSignature("nameValuePair :: String -> a -> { name :: String; value :: a; }")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "<A>(a: string) => (b: A) => { name: string; value: A }" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseIndexedRecord(t *testing.T) {
	t.Parallel()
	// attrValues :: { [String] :: a } -> [a]
	sig := ParseNixTypeSignature("attrValues :: { [String] :: a } -> [a]")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "<A>(a: Record<string, A>) => A[]" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

// A record field written TypeScript-style (`lib: any`, one colon) used to
// leave parseRecord at the same position forever. The parser runs on every
// doc comment the LSP sees, so it must terminate on any input. A deadline
// turns a regression into a failure instead of a hung test binary.
func TestParseRecordWithSingleColonFieldTerminates(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ParseNixTypeSignature("default :: { lib: any; [key: string]: any } -> any")
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ParseNixTypeSignature did not terminate on a single-colon record field")
	}
}

func TestParseMapAttrs(t *testing.T) {
	t.Parallel()
	// mapAttrs :: (String -> a -> b) -> { [String] :: a } -> { [String] :: b }
	sig := ParseNixTypeSignature("mapAttrs :: (String -> a -> b) -> { [String] :: a } -> { [String] :: b }")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	// Inner function params get fresh names: (a: string) => (b: A) => B
	expect := "<A, B>(a: (a: string) => (b: A) => B) => (b: Record<string, A>) => Record<string, B>"
	if ts != expect {
		t.Errorf("expected:\n  %s\ngot:\n  %s", expect, ts)
	}
}

func TestParseDerivation(t *testing.T) {
	t.Parallel()
	// makeBinPath :: [Derivation] -> String
	sig := ParseNixTypeSignature("makeBinPath :: [Derivation] -> String")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "(a: Derivation[]) => string" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseTrimWith(t *testing.T) {
	t.Parallel()
	// trimWith :: { start :: Bool; end :: Bool; } -> String -> String
	sig := ParseNixTypeSignature("trimWith :: { start :: Bool; end :: Bool; } -> String -> String")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "(a: { start: boolean; end: boolean }) => (b: string) => string" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseAny(t *testing.T) {
	t.Parallel()
	sig := ParseNixTypeSignature("attrByPath :: [String] -> Any -> AttrSet -> Any")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "(a: string[]) => (b: any) => (c: Record<string, any>) => any" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseFilterAttrs(t *testing.T) {
	t.Parallel()
	// filterAttrs :: (String -> a -> Bool) -> { [String] :: a } -> { [String] :: a }
	sig := ParseNixTypeSignature("filterAttrs :: (String -> a -> Bool) -> { [String] :: a } -> { [String] :: a }")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	expect := "<A>(a: (a: string) => (b: A) => boolean) => (b: Record<string, A>) => Record<string, A>"
	if ts != expect {
		t.Errorf("expected:\n  %s\ngot:\n  %s", expect, ts)
	}
}

func TestParseNoSignature(t *testing.T) {
	t.Parallel()
	sig := ParseNixTypeSignature("not a type signature")
	if sig != nil {
		t.Errorf("expected nil for non-signature, got %+v", sig)
	}
}

func TestParseIntArithmetic(t *testing.T) {
	t.Parallel()
	// mod :: Int -> Int -> Int
	sig := ParseNixTypeSignature("mod :: Int -> Int -> Int")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "(a: number) => (b: number) => number" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

func TestParseBoolReturn(t *testing.T) {
	t.Parallel()
	// all :: (a -> Bool) -> [a] -> Bool
	sig := ParseNixTypeSignature("all :: (a -> Bool) -> [a] -> Bool")
	if sig == nil {
		t.Fatal("nil")
	}
	ts := sig.ToTypeScript()
	t.Log("ts:", ts)
	if ts != "<A>(a: (a: A) => boolean) => (b: A[]) => boolean" {
		t.Errorf("unexpected TS: %s", ts)
	}
}

// --- ExtractDocTypeSignatures tests (extract from raw nix source) ---

func TestExtractFromNixSource(t *testing.T) {
	t.Parallel()
	source := `
  /**
    Concatenate strings with separator.

    # Type

    ` + "```" + `
    join :: String -> [String] -> String
    ` + "```" + `
  */
  join = builtins.concatStringsSep;

  /**
    Trim whitespace.

    # Type

    ` + "```" + `
    trim :: String -> String
    ` + "```" + `
  */
  trim = s: ...;
`
	sigs := ExtractDocTypeSignatures(source)
	if len(sigs) != 2 {
		t.Fatalf("expected 2 signatures, got %d", len(sigs))
	}
	if sigs[0].Name != "join" {
		t.Errorf("expected 'join', got %q", sigs[0].Name)
	}
	if sigs[1].Name != "trim" {
		t.Errorf("expected 'trim', got %q", sigs[1].Name)
	}
	t.Log("join:", sigs[0].ToTypeScript())
	t.Log("trim:", sigs[1].ToTypeScript())
}

func TestExtractNoTypes(t *testing.T) {
	t.Parallel()
	source := `{ lib }: rec { foo = 1; bar = 2; }`
	sigs := ExtractDocTypeSignatures(source)
	if len(sigs) != 0 {
		t.Errorf("expected 0 signatures, got %d", len(sigs))
	}
}
