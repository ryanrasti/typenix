// nix2ts prints the TypeScript AST that the nix parser generates for a .nix file.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/nixparser"
	"github.com/microsoft/typescript-go/internal/printer"
	"github.com/microsoft/typescript-go/internal/tspath"
)

// synthesizePositions walks the AST and sets all positions to -1
// so the printer synthesizes output instead of reading nix source text.
func synthesizePositions(node *ast.Node) {
	if node == nil {
		return
	}
	node.Loc = core.NewTextRange(-1, -1)
	node.ForEachChild(func(child *ast.Node) bool {
		synthesizePositions(child)
		return false
	})
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "usage: nix2ts <file.nix>\n")
		os.Exit(1)
	}

	fileName, _ := filepath.Abs(os.Args[1])
	content, err := os.ReadFile(fileName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error reading %s: %v\n", fileName, err)
		os.Exit(1)
	}

	opts := ast.SourceFileParseOptions{FileName: fileName, Path: tspath.Path(fileName)}
	sf := nixparser.ParseNixSourceFile(opts, string(content))

	// Synthesize all positions so the printer doesn't read nix source text.
	for _, stmt := range sf.Statements.Nodes {
		synthesizePositions(stmt)
	}

	emitContext := printer.NewEmitContext()
	p := printer.NewPrinter(
		printer.PrinterOptions{RemoveComments: true},
		printer.PrintHandlers{},
		emitContext,
	)

	output := p.Emit(sf.AsNode(), nil)
	fmt.Print(output)
}
