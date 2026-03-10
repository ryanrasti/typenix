package lsptest

import (
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/astnav"
)

// TestClassTransformIncompleteSelectCompletion verifies that `self.` (incomplete
// select) in a class-transformed lambda emits a PropertyAccessExpression with
// `this` as the object, enabling completions at the dot position.
func TestClassTransformIncompleteSelectCompletion(t *testing.T) {
	t.Parallel()

	nixSrc := `# @ts: class
finalAttrs: {
  pname = "redis";
  version = "8.2.3";
  tag = finalAttrs.;
}`

	p := makeProgram(t, map[string]string{"/test.nix": nixSrc})
	file := p.GetSourceFile("/test.nix")
	if file == nil {
		t.Fatal("could not get source file")
	}

	c, done := p.GetTypeChecker(t.Context())
	defer done()

	// Position right after "finalAttrs." — the dot
	dotIdx := strings.Index(nixSrc, "finalAttrs.;")
	if dotIdx < 0 {
		t.Fatal("could not find 'finalAttrs.;' in source")
	}
	dotPos := dotIdx + len("finalAttrs.") // position right after the dot

	// FindPrecedingToken is what completions use — should find the dot token
	prevToken := astnav.FindPrecedingToken(file, dotPos)
	if prevToken == nil {
		t.Fatal("no preceding token at dot position")
	}
	t.Logf("preceding token: kind=%s pos=%d end=%d", prevToken.Kind, prevToken.Pos(), prevToken.End())

	if prevToken.Kind != ast.KindDotToken {
		t.Fatalf("expected DotToken as preceding token, got %s", prevToken.Kind)
	}

	// The parent of the dot should be a PropertyAccessExpression
	pa := prevToken.Parent
	if pa == nil || pa.Kind != ast.KindPropertyAccessExpression {
		kind := ast.KindUnknown
		if pa != nil {
			kind = pa.Kind
		}
		t.Fatalf("expected PropertyAccessExpression parent of dot, got %s", kind)
	}

	// The object of the PropertyAccessExpression should be `this`
	obj := pa.Expression()
	if obj == nil || obj.Kind != ast.KindThisKeyword {
		kind := ast.KindUnknown
		if obj != nil {
			kind = obj.Kind
		}
		t.Fatalf("expected this keyword as PA object, got %s", kind)
	}

	// The type of `this` should have class member properties.
	// GetPropertiesOfType resolves the polymorphic `this` to actual members.
	tp := c.GetTypeAtLocation(obj)
	props := c.GetPropertiesOfType(tp)
	propNames := make(map[string]bool)
	for _, p := range props {
		propNames[p.Name] = true
	}
	t.Logf("this properties: %v", propNames)

	if !propNames["pname"] {
		t.Errorf("expected 'pname' in this properties")
	}
	if !propNames["version"] {
		t.Errorf("expected 'version' in this properties")
	}
	if !propNames["tag"] {
		t.Errorf("expected 'tag' in this properties")
	}
}
