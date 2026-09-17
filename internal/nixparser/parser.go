// Package nixparser converts .nix files into tsgo AST nodes using tree-sitter-nix.
package nixparser

import (
	"context"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/nixparser/treesitter_nix"
	tsparser "github.com/microsoft/typescript-go/internal/parser"
)

// NixScriptKind is the ScriptKind used for .nix files.
// We use ScriptKindTS so the checker includes diagnostics.
const NixScriptKind = core.ScriptKindTS

// extractTSBlock checks if a comment contains an @ts: block and returns
// the TypeScript content and its byte offset within the comment.
//
// Formats:
//   - `/* @ts: <content> */`  — block comment (imports, interfaces, multi-line)
//   - `# @ts: <content>`     — line comment (single-line declarations or annotations)
func extractTSBlock(comment string) (content string, offset int, ok bool) {
	if strings.HasPrefix(comment, "/* @ts:") {
		prefix := "/* @ts:"
		inner := strings.TrimPrefix(comment, prefix)
		inner = strings.TrimSuffix(strings.TrimSpace(inner), "*/")
		inner = strings.TrimSpace(inner)
		if len(inner) == 0 {
			return "", 0, false
		}
		contentStart := strings.Index(comment, inner)
		return inner, contentStart, true
	}
	if strings.HasPrefix(comment, "# @ts: ") {
		content := strings.TrimPrefix(comment, "# @ts: ")
		return content, len("# @ts: "), len(content) > 0
	}
	return "", 0, false
}

// ParseNixSourceFile parses a .nix file and returns a tsgo SourceFile.
func ParseNixSourceFile(opts ast.SourceFileParseOptions, sourceText string) *ast.SourceFile {
	parser := sitter.NewParser()
	parser.SetLanguage(treesitter_nix.GetLanguage())

	tree, err := parser.ParseCtx(context.Background(), nil, []byte(sourceText))
	if err != nil {
		return makeSourceFile(opts, sourceText, nil, nil)
	}

	c := &converter{
		factory:          &ast.NodeFactory{},
		source:           sourceText,
		impliedSignature: opts.NixSignature,
	}

	// Push a root scope with well-known nix globals so that `with` expressions
	// don't shadow them (e.g., `with foo; builtins.map ...` should use the global
	// `builtins`, not `foo.builtins`).
	// Note: `import` and `throw` are NOT added here — they need special handling
	// in isBareNixImport/isNixBuiltin which checks `inScope` to detect shadowing.
	c.pushScope()
	for _, g := range []string{"builtins", "true", "false", "null", "abort", "baseNameOf", "derivation", "derivationStrict", "dirOf", "map", "placeholder", "removeAttrs", "scopedImport", "toString"} {
		c.addToScope(g)
	}

	rootNode := tree.RootNode()

	// Check for a top-level doc comment with a type signature, and identify
	// the file's top-level expression (the root's first non-comment named
	// child) so isTopLevelLambda can later recognize the one lambda that
	// topLevelSig and impliedSignature apply to.
	// e.g. /** # Type \n ``` \n default :: Nixpkgs -> Derivation \n ``` \n */
	for i := 0; i < int(rootNode.ChildCount()); i++ {
		child := rootNode.Child(i)
		if child.Type() == "comment" {
			if c.topLevelSig == nil {
				if sigs := ExtractDocTypeSignatures(c.nodeText(child)); len(sigs) > 0 && sigs[0].Name == "default" {
					c.topLevelSig = sigs[0]
				}
			}
		} else if child.IsNamed() {
			if child.Type() == "function_expression" {
				c.rootLambdaNode = child
			}
			break // stop at first non-comment named node
		}
	}

	// Scan top-level block comments for /* @ts: ... */ blocks containing TS declarations.
	// Only /* @ts: */ block comments are processed here — line comments (# @ts:)
	// are inline annotations handled by findCommentBefore.
	var tsStmts []*ast.Node
	for i := 0; i < int(rootNode.ChildCount()); i++ {
		child := rootNode.Child(i)
		if child.Type() == "comment" {
			text := c.nodeText(child)
			if strings.HasPrefix(text, "/* @ts:") {
				if tsContent, contentOffset, ok := extractTSBlock(text); ok {
					globalOffset := int(child.StartByte()) + contentOffset
					tsOpts := ast.SourceFileParseOptions{FileName: opts.FileName, Path: opts.Path}
					tsSF := tsparser.ParseSourceFile(tsOpts, tsContent, core.ScriptKindTS)
					for _, stmt := range tsSF.Statements.Nodes {
						shiftNodePositions(stmt, globalOffset)
						tsStmts = append(tsStmts, stmt)
					}
				}
			}
		}
	}

	rootExpr := c.safeConvertNode(rootNode)

	var stmts []*ast.Node
	stmts = append(stmts, tsStmts...) // TS declarations first
	if rootExpr != nil {
		exportDefault := c.factory.NewExportAssignment(
			nil,   // modifiers (nil, same as real parser)
			false, // isExportEquals
			nil,   // typeNode
			rootExpr,
		)
		// Use the range of the actual expression node, not the entire source_code
		// node, so that @ts blocks at the top of the file don't overlap.
		exprRange := c.rng(rootNode)
		for i := 0; i < int(rootNode.NamedChildCount()); i++ {
			child := rootNode.NamedChild(i)
			if child.Type() != "comment" {
				exprRange = c.rng(child)
				break
			}
		}
		exportDefault.Loc = exprRange
		stmts = append(stmts, exportDefault)
	}

	sf := makeSourceFile(opts, sourceText, c.factory, stmts)

	// Register .nix path expressions as imports for module resolution
	// (go-to-definition, hover). The source text is nix, so the normal
	// ForEachDynamicImportOrRequireCall scanner can't find them.
	for _, pathNode := range c.nixPathImports {
		ast.SetImportsOfSourceFile(sf, append(sf.Imports(), pathNode))
	}

	return sf
}

// makeSourceFile builds a fully-initialized SourceFile.
func makeSourceFile(opts ast.SourceFileParseOptions, sourceText string, factory *ast.NodeFactory, stmts []*ast.Node) *ast.SourceFile {
	if factory == nil {
		factory = &ast.NodeFactory{}
	}

	endPos := len(sourceText)

	eof := factory.NewToken(ast.KindEndOfFile)
	eof.Loc = core.NewTextRange(endPos, endPos)

	stmtList := factory.NewNodeList(stmts)
	stmtList.Loc = core.NewTextRange(0, endPos)

	fileNode := factory.NewSourceFile(opts, sourceText, stmtList, eof)
	fileNode.Loc = core.NewTextRange(0, endPos)

	sf := fileNode.AsSourceFile()
	sf.ScriptKind = NixScriptKind
	sf.LanguageVariant = core.LanguageVariantStandard
	sf.IsDeclarationFile = false
	sf.IsNonTSSource = true
	sf.Identifiers = make(map[string]string)
	sf.NodeCount = factory.NodeCount()
	sf.TextCount = factory.TextCount()
	sf.SetDiagnostics(nil)

	setParents(fileNode, nil)

	ast.SetExternalModuleIndicator(sf, opts.ExternalModuleIndicatorOptions)

	// Collect imports from @ts blocks so the module resolver can find them.
	tsparser.CollectExternalModuleReferences(sf)

	return sf
}

// converter holds state for the tree-sitter CST → tsgo AST conversion.
type converter struct {
	factory     *ast.NodeFactory
	source      string
	scopes      []map[string]bool // stack of lexical scopes
	withExprs   []*ast.Node       // stack of active `with` expressions (inner = last)
	topLevelSig *NixTypeSignature // doc comment type sig on the file's top-level expression
	// rootLambdaNode is the file's top-level expression (the root's first
	// non-comment child), when that expression is itself a function_expression.
	// It is the single identity both topLevelSig (the `::` doc comment) and
	// impliedSignature (tsconfig's typenix.signatures glob) use to mean "the
	// top-level lambda", via isTopLevelLambda - one predicate, computed once
	// in ParseNixSourceFile, instead of a per-mechanism consume-once flag that
	// would fire on whichever formals conversion happens to run first.
	rootLambdaNode *sitter.Node
	// pendingReturnType is set when a `# @ts:` annotation on formals parses as a
	// function type `(args: A) => R`: A types the formals, R is applied to the
	// arrow function built for that lambda so its body is contextually typed.
	// Consumed (and cleared) by the lambda that read the annotation, so it
	// cannot leak into a nested lambda.
	pendingReturnType *ast.Node
	// impliedSignature is ast.SourceFileParseOptions.NixSignature: a type name
	// that tsconfig's `typenix.signatures` glob assigned to this file. Applied
	// to the file's top-level lambda (per isTopLevelLambda) exactly as if
	// `# @ts: <impliedSignature>` were written above its formals, when neither
	// an explicit annotation nor topLevelSig already claimed it.
	impliedSignature string
	imports          []*ast.Node       // collected import declarations from `import ./path.nix`
	nixPathImports   []*ast.Node       // .nix path expressions to register as module imports
	importNames      map[string]string // path → generated identifier name
	importCount      int               // counter for unique import names
	// classContext is non-nil when converting inside a class transform.
	// References to the self parameter are rewritten to `this`.
	classContext *classTransformContext
}

// classTransformContext tracks state for the self→this class transform.
type classTransformContext struct {
	selfParam string            // the nix parameter name that maps to `this` (e.g. "self")
	letVars   map[string]string // let-bound variable names → field name on `this` (e.g. "callLibs" → "callLibs")
}

// pushScope adds a new lexical scope.
func (c *converter) pushScope() {
	c.scopes = append(c.scopes, map[string]bool{})
}

// popScope removes the innermost lexical scope.
func (c *converter) popScope() {
	c.scopes = c.scopes[:len(c.scopes)-1]
}

// popScopeReturn removes and returns the innermost lexical scope.
func (c *converter) popScopeReturn() map[string]bool {
	s := c.scopes[len(c.scopes)-1]
	c.scopes = c.scopes[:len(c.scopes)-1]
	return s
}

// pushScopeWith adds a previously removed scope back.
func (c *converter) pushScopeWith(s map[string]bool) {
	c.scopes = append(c.scopes, s)
}

// addToScope registers a name in the current innermost scope.
func (c *converter) addToScope(name string) {
	if len(c.scopes) > 0 {
		c.scopes[len(c.scopes)-1][name] = true
	}
}

// inScope checks if a name is in any active lexical scope.
func (c *converter) inScope(name string) bool {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if c.scopes[i][name] {
			return true
		}
	}
	return false
}

// pushWith adds a with expression to the stack.
func (c *converter) pushWith(expr *ast.Node) {
	c.withExprs = append(c.withExprs, expr)
}

// popWith removes the innermost with expression.
func (c *converter) popWith() {
	c.withExprs = c.withExprs[:len(c.withExprs)-1]
}

// activeWith returns the innermost active with expression, or nil.
func (c *converter) activeWith() *ast.Node {
	if len(c.withExprs) > 0 {
		return c.withExprs[len(c.withExprs)-1]
	}
	return nil
}

func (c *converter) nodeText(n *sitter.Node) string {
	return c.source[n.StartByte():n.EndByte()]
}

// rng converts a tree-sitter node's byte range to a core.TextRange.
func (c *converter) rng(n *sitter.Node) core.TextRange {
	return core.NewTextRange(int(n.StartByte()), int(n.EndByte()))
}

// at sets Loc on a tsgo node from a tree-sitter node and returns it.
func (c *converter) at(tsNode *ast.Node, nixNode *sitter.Node) *ast.Node {
	if tsNode != nil && nixNode != nil {
		tsNode.Loc = c.rng(nixNode)
	}
	return tsNode
}

// safeConvertNode wraps convertNode with panic recovery.
func (c *converter) safeConvertNode(n *sitter.Node) (result *ast.Node) {
	defer func() {
		if r := recover(); r != nil {
			result = c.at(c.factory.NewIdentifier("undefined"), n)
		}
	}()
	return c.convertNode(n)
}

// convertNode dispatches on the tree-sitter node type. Never returns nil.
func (c *converter) convertNode(n *sitter.Node) *ast.Node {
	if n == nil {
		id := c.factory.NewIdentifier("undefined")
		id.Loc = core.NewTextRange(0, 0)
		return id
	}
	result := c.convertNodeInner(n)
	if result == nil {
		result = c.factory.NewIdentifier("undefined")
	}
	return c.at(result, n)
}

func (c *converter) convertNodeInner(n *sitter.Node) *ast.Node {
	switch n.Type() {
	case "source_code":
		// Skip leading comments to find the actual expression.
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			if child.Type() != "comment" {
				return c.convertNode(child)
			}
		}
		return nil
	case "function_expression":
		return c.convertFunction(n)
	case "attrset_expression":
		return c.convertAttrset(n)
	case "rec_attrset_expression":
		return c.convertRecAttrset(n)
	case "let_expression":
		return c.convertLet(n)
	case "if_expression":
		return c.convertIf(n)
	case "apply_expression":
		return c.convertApply(n)
	case "select_expression":
		return c.convertSelect(n)
	case "binary_expression":
		return c.convertBinary(n)
	case "unary_expression":
		return c.convertUnary(n)
	case "string_expression", "indented_string_expression":
		return c.convertString(n)
	case "integer_expression":
		return c.factory.NewNumericLiteral(c.nodeText(n), ast.TokenFlagsNone)
	case "float_expression":
		return c.factory.NewNumericLiteral(c.nodeText(n), ast.TokenFlagsNone)
	case "path_expression":
		pathText := c.nodeText(n)
		pathStr := c.factory.NewStringLiteral(pathText, ast.TokenFlagsNone)
		pathStr.Loc = c.rng(n)

		// For .nix paths (and directory paths that resolve to default.nix),
		// emit a type assertion so the module type flows through function calls:
		//   "./trivial.nix" as string & { readonly __import: typeof import("./trivial.nix")["default"] }
		// The __import brand is extracted by builtins.import's conditional type:
		//   import<T extends string>(path: T): T extends { readonly __import: infer M } ? M : any
		// The checker resolves the module directly via GetSourceFile (nix
		// fallback in resolveExternalModule) — no importPaths registration needed.
		//
		// Directory paths like ./lib resolve to ./lib/default.nix in nix,
		// so we use that as the import path while keeping the original text.
		importPath := pathText
		if strings.HasSuffix(pathText, ".nix") {
			// already a .nix path
		} else if lastSlash := strings.LastIndex(pathText, "/"); lastSlash >= 0 && !strings.Contains(pathText[lastSlash+1:], ".") {
			// directory-like path (no file extension) → append /default.nix
			importPath = pathText + "/default.nix"
		}

		if strings.HasSuffix(importPath, ".nix") {
			f := c.factory
			r := c.rng(n)

			// typeof import("./trivial.nix") or typeof import("./lib/default.nix")
			importPathStr := f.NewStringLiteral(importPath, ast.TokenFlagsNone)
			importPathStr.Loc = r
			litType := f.NewLiteralTypeNode(importPathStr)
			litType.Loc = r
			importType := f.NewImportTypeNode(true, litType, nil, nil, nil)
			importType.AsImportTypeNode().NixFailAsAny = true
			importType.Loc = r

			// ["default"]
			defaultStr := f.NewStringLiteral("default", ast.TokenFlagsNone)
			defaultStr.Loc = r
			defaultLitType := f.NewLiteralTypeNode(defaultStr)
			defaultLitType.Loc = r

			// typeof import("./trivial.nix")["default"]
			indexedAccess := f.NewIndexedAccessTypeNode(importType, defaultLitType)
			indexedAccess.Loc = r

			// { readonly __import: typeof import(...)["default"] }
			importIdent := f.NewIdentifier("__import")
			importIdent.Loc = r
			propSig := f.NewPropertySignatureDeclaration(
				f.NewModifierList([]*ast.Node{f.NewModifier(ast.KindReadonlyKeyword)}),
				importIdent,
				nil, // questionToken
				indexedAccess,
				nil, // initializer
			)
			propSig.Loc = r
			typeLit := f.NewTypeLiteralNode(f.NewNodeList([]*ast.Node{propSig}))
			typeLit.Loc = r

			// string & { readonly __import: ... }
			stringKw := f.NewKeywordTypeNode(ast.KindStringKeyword)
			stringKw.Loc = r
			intersection := f.NewIntersectionTypeNode(f.NewNodeList([]*ast.Node{stringKw, typeLit}))
			intersection.Loc = r

			// "./trivial.nix" as string & { readonly __import: ... }
			result := f.NewAsExpression(pathStr, intersection)
			result.Loc = r

			// Register the path for module resolution so go-to-definition works.
			// The source text is nix, so ForEachDynamicImportOrRequireCall won't
			// find the ImportTypeNode by scanning for "import" in the text.
			// Use importPath (which may have /default.nix appended for directories).
			importRegStr := f.NewStringLiteral(importPath, ast.TokenFlagsNone)
			importRegStr.Loc = r
			c.nixPathImports = append(c.nixPathImports, importRegStr)

			return result
		}

		return pathStr
	case "uri_expression":
		return c.factory.NewStringLiteral(c.nodeText(n), ast.TokenFlagsNone)
	case "hpath_expression":
		// Home path like ~/.ssh/id_ed25519.pub — convert to string literal.
		return c.factory.NewStringLiteral(c.nodeText(n), ast.TokenFlagsNone)
	case "spath_expression":
		// Search path like <nixpkgs> or <nix/fetchurl.nix> — convert to string literal.
		return c.factory.NewStringLiteral(c.nodeText(n), ast.TokenFlagsNone)
	case "variable_expression", "identifier":
		name := c.nodeText(n)
		switch name {
		case "true":
			return c.factory.NewToken(ast.KindTrueKeyword)
		case "false":
			return c.factory.NewToken(ast.KindFalseKeyword)
		case "null":
			return c.factory.NewToken(ast.KindNullKeyword)
		}
		// Class transform: rewrite self parameter and let-bound vars to `this`/`this.#field`.
		if c.classContext != nil {
			if name == c.classContext.selfParam {
				thisKw := c.factory.NewKeywordExpression(ast.KindThisKeyword)
				thisKw.Loc = c.rng(n)
				return thisKw
			}
			if fieldName, ok := c.classContext.letVars[name]; ok {
				rng := c.rng(n)
				// Make `this` keyword non-hoverable by giving it Loc (0,0).
				// setParents will preserve this since it's not negative.
				// Hovering over the original nix identifier then resolves to
				// the field (#callLibs) and shows the correct function type
				// instead of "this".
				thisKw := c.factory.NewKeywordExpression(ast.KindThisKeyword)
				thisKw.Loc = core.NewTextRange(0, 0)
				fieldId := c.factory.NewPrivateIdentifier("#" + fieldName)
				fieldId.Loc = rng
				access := c.factory.NewPropertyAccessExpression(thisKw, nil, fieldId, ast.NodeFlagsNone)
				access.Loc = rng
				return access
			}
		}
		// If inside a `with` and name is not in lexical scope,
		// emit (withExpr as any).name to avoid TS2339 property-not-found errors.
		// Nix `with` is dynamically scoped and may chain multiple scopes,
		// so we can't statically know which scope provides which name.
		if withExpr := c.activeWith(); withExpr != nil && !c.inScope(name) {
			// Cast withExpr to any to suppress property access errors.
			anyType := c.factory.NewKeywordTypeNode(ast.KindAnyKeyword)
			anyType.Loc = c.rng(n)
			asAny := c.factory.NewAsExpression(withExpr, anyType)
			asAny.Loc = c.rng(n)
			propId := c.factory.NewIdentifier(sanitizeIdentifier(name))
			propId.Loc = c.rng(n)
			access := c.factory.NewPropertyAccessExpression(asAny, nil, propId, ast.NodeFlagsNone)
			access.Loc = c.rng(n)
			return access
		}
		// Bare `throw` and `import` are Nix builtins available everywhere.
		// When not shadowed in scope, rewrite to `builtins.throw` / `builtins.import`.
		if !c.inScope(name) && (name == "throw" || name == "import") {
			builtinsId := c.factory.NewIdentifier("builtins")
			builtinsId.Loc = c.rng(n)
			propId := c.factory.NewIdentifier(name)
			propId.Loc = c.rng(n)
			access := c.factory.NewPropertyAccessExpression(builtinsId, nil, propId, ast.NodeFlagsNone)
			access.Loc = c.rng(n)
			return access
		}
		return c.factory.NewIdentifier(sanitizeIdentifier(name))
	case "list_expression":
		return c.convertList(n)
	case "parenthesized_expression":
		// Skip comment nodes to find the actual expression.
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			if child.Type() != "comment" {
				return c.convertNode(child)
			}
		}
		return nil
	case "with_expression":
		return c.convertWith(n)
	case "assert_expression":
		return c.convertAssert(n)
	case "has_attr_expression":
		return c.convertHasAttr(n)
	case "inherit", "inherit_from", "comment":
		return nil
	default:
		return c.factory.NewIdentifier("undefined")
	}
}

// convertFunction handles { formals }: body and x: body
func (c *converter) convertFunction(n *sitter.Node) *ast.Node {
	f := c.factory
	formalsNode := findChild(n, "formals")

	if formalsNode != nil {
		bodyNode := findBodyChild(n, formalsNode)
		// isTopLevel gates both topLevelSig and impliedSignature: only the
		// file's actual top-level lambda may claim either (see isTopLevelLambda).
		isTopLevel := c.isTopLevelLambda(n)

		// Check for @-pattern: { a, b }@args — the identifier sibling of formals
		var atPatternName string
		var atPatternNode *sitter.Node
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			if child.Type() == "identifier" && child != formalsNode {
				atPatternName = c.nodeText(child)
				atPatternNode = child
				break
			}
		}

		// Register formal parameter names in scope for body conversion.
		c.pushScope()
		for i := 0; i < int(formalsNode.NamedChildCount()); i++ {
			child := formalsNode.NamedChild(i)
			if child.Type() == "formal" {
				nameNode := findChild(child, "identifier")
				if nameNode != nil {
					c.addToScope(c.nodeText(nameNode))
				}
			}
		}
		if atPatternName != "" {
			c.addToScope(atPatternName)
			c.addToScope(sanitizeIdentifier(atPatternName))
		}

		var params []*ast.Node
		var block *ast.Node
		// returnType is captured immediately after the annotation is parsed and
		// before the body is converted, so a nested lambda's own (unconditional)
		// capture-and-clear of c.pendingReturnType at its own return statement
		// can never consume the outer lambda's pending value.
		var returnType *ast.Node

		if atPatternName != "" && atPatternNode != nil {
			// @-pattern: convert `{ a, b, ... }@args: body` to
			// `(args: { a?: any; b?: any; [key: string]: any }) => { var { a, b, ... } = args; return body; }`
			// This makes `args` available in default values and body,
			// and gives it a structured type matching the formals.
			safeName := sanitizeIdentifier(atPatternName)
			paramId := f.NewIdentifier(safeName)
			paramId.Loc = c.rng(atPatternNode)

			// Build the type literal from formals (same as convertFormals uses).
			formalsType, _ := c.buildFormalsTypeLiteral(formalsNode)

			// Check for a `# @ts: Type` comment preceding the formals.
			// Comment may be a sibling of the function_expression (parent).
			var explicitAnnotation bool
			if r := c.findCommentBefore(formalsNode); r != nil && r.hasTSType {
				if p, ret := c.classifyAnnotation(r.tsTypeStr, c.parseTSTypeExpression(r.tsTypeStr, c.rng(formalsNode)), c.rng(formalsNode)); p != nil {
					formalsType, c.pendingReturnType = p, ret
					explicitAnnotation = true
				}
			} else if formalsNode.Parent() != nil {
				if r := c.findCommentBefore(formalsNode.Parent()); r != nil && r.hasTSType {
					if p, ret := c.classifyAnnotation(r.tsTypeStr, c.parseTSTypeExpression(r.tsTypeStr, c.rng(formalsNode)), c.rng(formalsNode)); p != nil {
						formalsType, c.pendingReturnType = p, ret
						explicitAnnotation = true
					}
				}
			}
			// No explicit annotation: fall back to tsconfig's implied signature
			// (typenix.signatures glob), applied only to the top-level lambda.
			if !explicitAnnotation {
				if p, ret := c.impliedAnnotationFor(isTopLevel, c.rng(formalsNode)); p != nil {
					formalsType, c.pendingReturnType = p, ret
				}
			}

			param := f.NewParameterDeclaration(nil, nil, paramId, nil, formalsType, nil)
			param.Loc = c.rng(atPatternNode)
			params = []*ast.Node{param}

			returnType = c.pendingReturnType
			c.pendingReturnType = nil

			// Build destructuring statement: var { a, b = default, ... } = args;
			var elements []*ast.Node
			for i := 0; i < int(formalsNode.NamedChildCount()); i++ {
				child := formalsNode.NamedChild(i)
				if child.Type() != "formal" {
					continue
				}
				nameNode := findChild(child, "identifier")
				if nameNode == nil {
					continue
				}
				formalName := c.nodeText(nameNode)
				safeFormal := sanitizeIdentifier(formalName)

				var defaultVal *ast.Node
				for j := 0; j < int(child.NamedChildCount()); j++ {
					dc := child.NamedChild(j)
					if dc.Type() != "identifier" && dc.Type() != "comment" {
						defaultVal = c.convertNode(dc)
						break
					}
				}

				bindIdent := f.NewIdentifier(safeFormal)
				bindIdent.Loc = c.rng(nameNode)
				elem := f.NewBindingElement(nil, nil, bindIdent, defaultVal)
				elem.Loc = c.rng(child)
				elements = append(elements, elem)
			}

			elemList := f.NewNodeList(elements)
			elemList.Loc = c.rng(formalsNode)
			bindingPat := f.NewBindingPattern(ast.KindObjectBindingPattern, elemList)
			bindingPat.Loc = c.rng(formalsNode)

			argsRef := f.NewIdentifier(safeName)
			argsRef.Loc = c.rng(atPatternNode)
			decl := f.NewVariableDeclaration(bindingPat, nil, nil, argsRef)
			decl.Loc = c.rng(formalsNode)
			declNodes := f.NewNodeList([]*ast.Node{decl})
			declNodes.Loc = c.rng(formalsNode)
			declList := f.NewVariableDeclarationList(ast.NodeFlagsNone, declNodes)
			declList.Loc = c.rng(formalsNode)
			varStmt := f.NewVariableStatement(nil, declList)
			varStmt.Loc = c.rng(formalsNode)

			innerBlock := c.buildFunctionBlock(n, bodyNode)
			var stmts []*ast.Node
			stmts = append(stmts, varStmt)
			if innerBlock.Kind == ast.KindBlock {
				stmts = append(stmts, innerBlock.AsBlock().Statements.Nodes...)
			}
			stmtList := f.NewNodeList(stmts)
			// Use body range (not whole function range) so the block doesn't
			// overlap with the parameter Loc — this ensures hover/go-to-def
			// resolves to the parameter identifier, not the block.
			blockRange := c.rng(n)
			if bodyNode != nil {
				blockRange = c.rng(bodyNode)
			}
			stmtList.Loc = blockRange
			block = f.NewBlock(stmtList, true)
			block.Loc = blockRange
		} else {
			params = c.convertFormals(formalsNode, isTopLevel)
			returnType = c.pendingReturnType
			c.pendingReturnType = nil
			block = c.buildFunctionBlock(n, bodyNode)
		}

		c.popScope()

		arrow := f.NewToken(ast.KindEqualsGreaterThanToken)
		// Position arrow so start and end are on the same line
		// (avoids TS1200 "line terminator not permitted before arrow").
		if bodyNode != nil {
			bStart := int(bodyNode.StartByte())
			arrow.Loc = core.NewTextRange(bStart, bStart+1)
		} else {
			ePos := int(n.EndByte())
			arrow.Loc = core.NewTextRange(ePos-1, ePos)
		}

		paramList := f.NewNodeList(params)
		if atPatternNode != nil {
			// For @-patterns, the param list must cover the @-binding identifier
			// so hover/go-to-def can resolve to it.
			paramList.Loc = core.NewTextRange(int(formalsNode.StartByte()), int(atPatternNode.EndByte()))
		} else {
			paramList.Loc = c.rng(formalsNode)
		}

		return f.NewArrowFunction(
			nil, nil,
			paramList,
			returnType, nil,
			arrow,
			block,
		)
	}

	// Simple function: x: body
	paramNode := findChild(n, "identifier")
	bodyNode := findBodyChild(n, paramNode)

	paramName := "x"
	if paramNode != nil {
		paramName = c.nodeText(paramNode)
	}

	// Check for @ts: class annotation — triggers class transform
	// for self-referential lambdas like mkDerivation's finalAttrs pattern.
	// The annotation goes before the lambda: `# @ts: class\n(finalAttrs: { ... })`
	// Check both direct siblings and parent's siblings (for apply_expression args).
	classAnnotation := c.findPrecedingDocType(n)
	if classAnnotation == nil && n.Parent() != nil {
		classAnnotation = c.findPrecedingDocType(n.Parent())
	}
	if classAnnotation != nil && classAnnotation.hasTSType {
		if _, ok := extractClassAnnotation(classAnnotation.tsTypeStr); ok {
			classExpr := c.convertClassFromLambda(n)
			classExpr.Loc = c.rng(n)
			return classExpr
		}
	}

	paramIdent := f.NewIdentifier(sanitizeIdentifier(paramName))
	if paramNode != nil {
		paramIdent.Loc = c.rng(paramNode)
	}

	anyKw := f.NewKeywordTypeNode(ast.KindAnyKeyword)
	anyKw.Loc = c.rng(n)

	param := f.NewParameterDeclaration(nil, nil, paramIdent, nil, anyKw, nil)
	if paramNode != nil {
		param.Loc = c.rng(paramNode)
	} else {
		param.Loc = c.rng(n)
	}

	paramList := f.NewNodeList([]*ast.Node{param})
	paramList.Loc = param.Loc

	c.pushScope()
	c.addToScope(paramName)
	block := c.buildFunctionBlock(n, bodyNode)
	c.popScope()

	arrow := f.NewToken(ast.KindEqualsGreaterThanToken)
	if bodyNode != nil {
		bStart := int(bodyNode.StartByte())
		arrow.Loc = core.NewTextRange(bStart, bStart+1)
	} else {
		arrow.Loc = c.rng(n)
	}

	return f.NewArrowFunction(nil, nil, paramList, nil, nil, arrow, block)
}

// buildFunctionBlock builds a Block for a function body.
// Let expressions in the body are handled by convertLet (IIFE), same as
// everywhere else — no special flattening needed.
func (c *converter) buildFunctionBlock(fnNode *sitter.Node, bodyNode *sitter.Node) *ast.Node {
	f := c.factory
	var bodyExpr *ast.Node

	if bodyNode != nil {
		bodyExpr = c.convertNode(bodyNode)
	} else {
		bodyExpr = c.at(f.NewIdentifier("undefined"), fnNode)
	}

	retStmt := f.NewReturnStatement(bodyExpr)
	retStmt.Loc = bodyExpr.Loc

	stmtList := f.NewNodeList([]*ast.Node{retStmt})
	stmtList.Loc = c.rng(fnNode)
	block := f.NewBlock(stmtList, true)
	if bodyNode != nil {
		block.Loc = c.rng(bodyNode)
	} else {
		block.Loc = c.rng(fnNode)
	}
	return block
}

// buildFormalsTypeLiteral builds a TypeLiteral node from a formals node,
// with property signatures for each formal and an index signature.
// Returns (typeLiteral, bindingElements).
func (c *converter) buildFormalsTypeLiteral(n *sitter.Node) (*ast.Node, []*ast.Node) {
	f := c.factory
	var elements []*ast.Node
	var typeMembers []*ast.Node
	seenFormals := make(map[string]bool)

	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		if child.Type() != "formal" {
			continue
		}
		nameNode := findChild(child, "identifier")
		if nameNode == nil {
			continue
		}
		name := c.nodeText(nameNode)
		safeName := sanitizeIdentifier(name)

		// Skip duplicate sanitized names (e.g., xkeyboard-config and xkeyboard_config).
		if seenFormals[safeName] {
			continue
		}
		seenFormals[safeName] = true

		bindIdent := f.NewIdentifier(safeName)
		bindIdent.Loc = c.rng(nameNode)

		// Don't include default values in the binding elements — they can
		// reference other formals that appear later in the destructuring pattern,
		// which TS disallows (TS2373). The type's `?` marker is sufficient.
		elem := f.NewBindingElement(nil, nil, bindIdent, nil)
		elem.Loc = c.rng(child)
		elements = append(elements, elem)

		// Check for a preceding `# @ts: Type` comment on this formal.
		var memberType *ast.Node
		hasExplicitType := false
		if i > 0 {
			prev := n.NamedChild(i - 1)
			if prev.Type() == "comment" {
				commentText := c.nodeText(prev)
				if strings.HasPrefix(commentText, "# @ts: ") {
					tsTypeStr := strings.TrimPrefix(commentText, "# @ts: ")
					memberType = c.parseTSTypeExpression(tsTypeStr, c.rng(prev))
					hasExplicitType = memberType != nil
				}
			}
		}
		if memberType == nil {
			memberType = f.NewKeywordTypeNode(ast.KindAnyKeyword)
			memberType.Loc = c.rng(nameNode)
		}

		// Make formals optional unless they have an explicit @ts: type annotation.
		// In nix, callPackage and similar mechanisms auto-fill missing arguments,
		// so unannotated formals are optional. But if explicitly typed, assume required.
		var questionToken *ast.Node
		if !hasExplicitType {
			questionToken = f.NewToken(ast.KindQuestionToken)
			questionToken.Loc = c.rng(child)
		}

		propName := f.NewIdentifier(safeName)
		propName.Loc = c.rng(nameNode)

		propSig := f.NewPropertySignatureDeclaration(nil, propName, questionToken, memberType, nil)
		propSig.Loc = c.rng(child)
		typeMembers = append(typeMembers, propSig)
	}

	// Index signature: [key: string]: any
	keyIdent := f.NewIdentifier("key")
	keyIdent.Loc = c.rng(n)
	keyType := f.NewKeywordTypeNode(ast.KindStringKeyword)
	keyType.Loc = c.rng(n)
	keyParam := f.NewParameterDeclaration(nil, nil, keyIdent, nil, keyType, nil)
	keyParam.Loc = c.rng(n)
	keyParamList := f.NewNodeList([]*ast.Node{keyParam})
	keyParamList.Loc = c.rng(n)
	indexRetType := f.NewKeywordTypeNode(ast.KindAnyKeyword)
	indexRetType.Loc = c.rng(n)
	indexSig := f.NewIndexSignatureDeclaration(nil, keyParamList, indexRetType)
	indexSig.Loc = c.rng(n)
	typeMembers = append(typeMembers, indexSig)

	memberList := f.NewNodeList(typeMembers)
	memberList.Loc = c.rng(n)
	typeLiteral := f.NewTypeLiteralNode(memberList)
	typeLiteral.Loc = c.rng(n)

	return typeLiteral, elements
}

// convertFormals converts { a, b ? default, ... } to a TS destructured parameter.
func (c *converter) convertFormals(n *sitter.Node, isTopLevel bool) []*ast.Node {
	f := c.factory

	typeLiteral, elements := c.buildFormalsTypeLiteral(n)

	elemList := f.NewNodeList(elements)
	elemList.Loc = c.rng(n)
	bindingPat := f.NewBindingPattern(ast.KindObjectBindingPattern, elemList)
	bindingPat.Loc = c.rng(n)

	// Check for a `# @ts: Type` comment preceding the formals `{ ... }`.
	// This annotates the whole parameter type (e.g. `# @ts: Nixpkgs`).
	// The comment is typically a sibling of the function_expression (parent of formals),
	// not a sibling of the formals node itself.
	var paramType *ast.Node
	if r := c.findCommentBefore(n); r != nil && r.hasTSType {
		paramType, c.pendingReturnType = c.classifyAnnotation(r.tsTypeStr, c.parseTSTypeExpression(r.tsTypeStr, c.rng(n)), c.rng(n))
	} else if n.Parent() != nil {
		if r := c.findCommentBefore(n.Parent()); r != nil && r.hasTSType {
			paramType, c.pendingReturnType = c.classifyAnnotation(r.tsTypeStr, c.parseTSTypeExpression(r.tsTypeStr, c.rng(n)), c.rng(n))
		}
	}

	// No explicit annotation: the file's own `::` doc-comment signature
	// (e.g. default :: Nixpkgs -> Derivation) outranks tsconfig's glob, so it
	// is tried first and only for the top-level lambda. Use its argument type
	// instead of the inline type literal — but only if the annotation produces
	// something more specific than `any`. Otherwise keep the structural type
	// from the formals pattern so destructured parameters retain their types
	// from callPackage resolution.
	if paramType == nil && isTopLevel && c.topLevelSig != nil {
		if ft, ok := c.topLevelSig.NixType.(*NixFuncType); ok {
			annotType := c.nixTypeToAST(ft.Arg, c.rng(n))
			if annotType.Kind != ast.KindAnyKeyword {
				paramType = annotType
			}
		}
	}

	// Still nothing: fall back to tsconfig's implied signature (typenix.signatures
	// glob), the lowest-priority form - also only for the top-level lambda.
	if paramType == nil {
		if p, ret := c.impliedAnnotationFor(isTopLevel, c.rng(n)); p != nil {
			paramType, c.pendingReturnType = p, ret
		}
	}
	if paramType == nil {
		paramType = typeLiteral
	}

	param := f.NewParameterDeclaration(nil, nil, bindingPat, nil, paramType, nil)
	param.Loc = c.rng(n)

	return []*ast.Node{param}
}

// convertAttrset converts { a = 1; b = 2; } to an object literal.
// attrBinding holds a parsed binding before merging.
type attrBinding struct {
	// keyText is the sanitized text of the first attrpath component (for grouping).
	keyText string
	// origKeyText is the original (unsanitized) text of the first attrpath component.
	origKeyText string
	// keyNode is the AST identifier for the first component.
	keyNode *ast.Node
	// rest is the remaining attrpath components (nil for simple x = val bindings).
	rest []*ast.Node
	// value is the converted value expression.
	value *ast.Node
	// nixNode is the tree-sitter binding node (for source positions).
	nixNode *sitter.Node
	// valueSitterNode is the tree-sitter value node (for extracting param names).
	valueSitterNode *sitter.Node
	// typeSig is the doc comment type signature, if found.
	typeSig *NixTypeSignature
	// tsTypeNode is a parsed TS type from an @ts: annotation.
	tsTypeNode *ast.Node
}

func (c *converter) convertAttrset(n *sitter.Node) *ast.Node {
	f := c.factory
	var props []*ast.Node

	// Collect bindings, grouping nested attrpaths by their first component.
	// Maintains insertion order via orderedKeys.
	groups := make(map[string][]attrBinding)
	var orderedKeys []string

	// Ordered list of items to emit (binding groups and inherit/inherit_from props).
	type attrItem struct {
		groupKey string        // non-empty → binding group
		prop     *ast.Node     // non-nil → inherit/inherit_from property
		startPos uint32        // source position
	}
	var items []attrItem

	c.walkBindings(n, func(child *sitter.Node) {
		switch child.Type() {
		case "binding":
			ab := c.parseBinding(child)
			if ab == nil {
				return
			}
			// Group by original (unsanitized) key to avoid merging
			// identically-sanitized but distinct keys.
			groupKey := ab.origKeyText
			if groupKey == "" {
				groupKey = ab.keyText
			}
			if _, seen := groups[groupKey]; !seen {
				orderedKeys = append(orderedKeys, groupKey)
				items = append(items, attrItem{groupKey: groupKey, startPos: child.StartByte()})
			}
			groups[groupKey] = append(groups[groupKey], *ab)
		case "inherit":
			for _, p := range c.convertInherit(child) {
				items = append(items, attrItem{prop: p, startPos: child.StartByte()})
			}
		case "inherit_from":
			for _, p := range c.convertInheritFrom(child) {
				items = append(items, attrItem{prop: p, startPos: child.StartByte()})
			}
		}
	})

	// Track which sanitized keys have been emitted to detect collisions.
	emittedKeys := make(map[string]bool)

	// Helper: get sanitized name from a property node.
	getPropSanitizedName := func(p *ast.Node) string {
		if p.Kind == ast.KindShorthandPropertyAssignment {
			return p.AsShorthandPropertyAssignment().Name().AsIdentifier().Text
		}
		if p.Kind == ast.KindPropertyAssignment {
			nameNode := p.AsPropertyAssignment().Name()
			if nameNode.Kind == ast.KindIdentifier {
				return nameNode.AsIdentifier().Text
			}
		}
		return ""
	}

	// Emit items in order, handling collisions.
	for _, item := range items {
		if item.groupKey != "" {
			bindings := groups[item.groupKey]
			sanitizedKey := bindings[0].keyText
			propName := bindings[0].keyNode
			if emittedKeys[sanitizedKey] {
				// Duplicate sanitized key — skip to avoid TS1117.
				continue
			}
			emittedKeys[sanitizedKey] = true

			if len(bindings) == 1 && len(bindings[0].rest) == 0 {
				ab := bindings[0]
				// Don't pass type annotations to property assignments in object
				// literals — TS uses them to create contextual types that can
				// conflict with other properties. Type annotations are only
				// useful on variable declarations (let/rec bindings).
				pa := f.NewPropertyAssignment(nil, propName, nil, nil, ab.value)
				pa.Loc = c.rng(ab.nixNode)
				props = append(props, pa)
			} else {
				innerObj := c.mergeBindings(bindings)
				pa := f.NewPropertyAssignment(nil, propName, nil, nil, innerObj)
				pa.Loc = c.rng(bindings[0].nixNode)
				props = append(props, pa)
			}
		} else if item.prop != nil {
			p := item.prop
			sanitizedName := getPropSanitizedName(p)
			if sanitizedName != "" && emittedKeys[sanitizedName] {
				// Duplicate sanitized property name — skip to avoid TS1117.
				// In nix, the first definition wins; the duplicate is dropped.
				continue
			}
			if sanitizedName != "" {
				emittedKeys[sanitizedName] = true
			}
			props = append(props, p)
		}
	}

	propList := f.NewNodeList(props)
	propList.Loc = c.rng(n)
	return f.NewObjectLiteralExpression(propList, len(props) > 1)
}

// mergeBindings takes bindings that share the same outer key and recursively
// groups them by their next attrpath component, producing a nested object literal.
// E.g., bindings for { a.b = 1; a.c = 2; } (after grouping by "a") produce { b: 1, c: 2 }.
func (c *converter) mergeBindings(bindings []attrBinding) *ast.Node {
	f := c.factory
	var props []*ast.Node

	// Re-key bindings by their next path component (rest[0]).
	groups := make(map[string][]attrBinding)
	var orderedKeys []string

	directValueSeen := false
	for _, ab := range bindings {
		if len(ab.rest) == 0 {
			// Direct value — both `a = 1` and `a.b = 2` exist (Nix error, but handle gracefully).
			// Skip duplicates to avoid TS1117.
			if directValueSeen {
				continue
			}
			directValueSeen = true
			pa := f.NewPropertyAssignment(nil, ab.keyNode, nil, nil, ab.value)
			pa.Loc = c.rng(ab.nixNode)
			props = append(props, pa)
			continue
		}

		nextKey := ""
		if ab.rest[0].Kind == ast.KindIdentifier {
			nextKey = ab.rest[0].AsIdentifier().Text
		} else {
			nextKey = c.source[ab.rest[0].Loc.Pos():ab.rest[0].Loc.End()]
		}

		if _, seen := groups[nextKey]; !seen {
			orderedKeys = append(orderedKeys, nextKey)
		}
		groups[nextKey] = append(groups[nextKey], attrBinding{
			keyText:    nextKey,
			keyNode:    ab.rest[0],
			rest:       ab.rest[1:],
			value:      ab.value,
			nixNode:    ab.nixNode,
			typeSig:    ab.typeSig,
			tsTypeNode: ab.tsTypeNode,
		})
	}

	for _, key := range orderedKeys {
		inner := groups[key]
		if len(inner) == 1 && len(inner[0].rest) == 0 {
			// Leaf binding.
			ab := inner[0]
			var typeNode *ast.Node
			if ab.tsTypeNode != nil {
				typeNode = ab.tsTypeNode
			} else if ab.typeSig != nil {
				typeNode = c.nixSigToTypeNode(ab.typeSig, c.rng(ab.nixNode), ab.valueSitterNode)
			}
			pa := f.NewPropertyAssignment(nil, ab.keyNode, nil, typeNode, ab.value)
			pa.Loc = c.rng(ab.nixNode)
			props = append(props, pa)
		} else {
			// Recurse to merge deeper nesting.
			innerObj := c.mergeBindings(inner)
			pa := f.NewPropertyAssignment(nil, inner[0].keyNode, nil, nil, innerObj)
			pa.Loc = c.rng(inner[0].nixNode)
			props = append(props, pa)
		}
	}

	propList := f.NewNodeList(props)
	if len(bindings) > 0 {
		propList.Loc = c.rng(bindings[0].nixNode)
	}
	obj := f.NewObjectLiteralExpression(propList, len(props) > 1)
	if len(bindings) > 0 {
		obj.Loc = c.rng(bindings[0].nixNode)
	}
	return obj
}

// convertRecAttrset handles `rec { a = 1; b = a + 1; }`.
// All binding names are in scope for all values (mutual recursion).
// Emits: (() => { let a = 1; let b = a + 1; return { a, b }; })()
func (c *converter) convertRecAttrset(n *sitter.Node) *ast.Node {
	f := c.factory

	// First pass: collect all top-level binding names (no value conversion).
	c.pushScope()
	c.walkBindings(n, func(child *sitter.Node) {
		switch child.Type() {
		case "binding":
			attrPath := findChild(child, "attrpath")
			if attrPath == nil {
				return
			}
			parts := c.attrpathParts(attrPath)
			if len(parts) > 0 && parts[0].Kind == ast.KindIdentifier {
				c.addToScope(parts[0].AsIdentifier().Text)
			}
		case "inherit":
			for i := 0; i < int(child.NamedChildCount()); i++ {
				ic := child.NamedChild(i)
				if ic.Type() == "inherited_attrs" {
					for j := 0; j < int(ic.NamedChildCount()); j++ {
						attr := ic.NamedChild(j)
						if attr.Type() == "identifier" {
							c.addToScope(c.nodeText(attr))
						}
					}
				} else if ic.Type() == "identifier" {
					c.addToScope(c.nodeText(ic))
				}
			}
		case "inherit_from":
			for i := 0; i < int(child.NamedChildCount()); i++ {
				ic := child.NamedChild(i)
				if ic.Type() == "inherited_attrs" {
					for j := 0; j < int(ic.NamedChildCount()); j++ {
						attr := ic.NamedChild(j)
						if attr.Type() == "identifier" {
							c.addToScope(c.nodeText(attr))
						}
					}
				}
			}
		}
	})

	// Second pass: convert values with all sibling names in scope.
	// Group bindings by top-level key to merge dotted attrpaths.
	var stmts []*ast.Node
	var returnProps []*ast.Node

	recGroups := make(map[string][]attrBinding)
	var recOrderedKeys []string
	var inheritNodes []*sitter.Node

	// Collect bindings and inherit nodes, then sort by source position
	// so that inherit_from declarations appear before bindings that reference them.
	type recItem struct {
		groupKey string       // non-empty → binding group
		inherit  *sitter.Node // non-nil → inherit/inherit_from node
		startPos uint32
	}
	var recItems []recItem

	c.walkBindings(n, func(child *sitter.Node) {
		switch child.Type() {
		case "binding":
			ab := c.parseBinding(child)
			if ab == nil {
				return
			}
			if _, seen := recGroups[ab.keyText]; !seen {
				recOrderedKeys = append(recOrderedKeys, ab.keyText)
				recItems = append(recItems, recItem{groupKey: ab.keyText, startPos: child.StartByte()})
			}
			recGroups[ab.keyText] = append(recGroups[ab.keyText], *ab)
		case "inherit", "inherit_from":
			inheritNodes = append(inheritNodes, child)
			recItems = append(recItems, recItem{inherit: child, startPos: child.StartByte()})
		}
	})

	// Sort by source position to preserve original declaration order.
	for i := 1; i < len(recItems); i++ {
		for j := i; j > 0 && recItems[j].startPos < recItems[j-1].startPos; j-- {
			recItems[j], recItems[j-1] = recItems[j-1], recItems[j]
		}
	}

	// Emit items in source order.
	emittedRecKeys := make(map[string]bool)
	for _, item := range recItems {
		if item.groupKey != "" {
			if emittedRecKeys[item.groupKey] {
				continue
			}
			emittedRecKeys[item.groupKey] = true

			bindings := recGroups[item.groupKey]
			ab := bindings[0]

			var val *ast.Node
			var typeNode *ast.Node
			if len(bindings) == 1 && len(bindings[0].rest) == 0 {
				// Use doc comment type annotation if available.
				if ab.tsTypeNode != nil {
					typeNode = ab.tsTypeNode
					// Wrap body with `as any` to suppress type errors while
					// keeping the body alive for hover/go-to-definition.
					anyKw := f.NewKeywordTypeNode(ast.KindAnyKeyword)
					anyKw.Loc = c.rng(ab.nixNode)
					val = f.NewAsExpression(ab.value, anyKw)
					val.Loc = c.rng(ab.nixNode)
				} else if ab.typeSig != nil {
					typeNode = c.nixSigToTypeNode(ab.typeSig, c.rng(ab.nixNode), ab.valueSitterNode)
					// Wrap body with `as any` to suppress type errors while
					// keeping the body alive for hover/go-to-definition.
					anyKw2 := f.NewKeywordTypeNode(ast.KindAnyKeyword)
					anyKw2.Loc = c.rng(ab.nixNode)
					val = f.NewAsExpression(ab.value, anyKw2)
					val.Loc = c.rng(ab.nixNode)
				} else {
					val = ab.value
				}
			} else {
				val = c.mergeBindings(bindings)
			}

			nameIdent := f.NewIdentifier(ab.keyText)
			nameIdent.Loc = ab.keyNode.Loc

			// Let TS infer types from initializers; type annotations override.
			decl := f.NewVariableDeclaration(nameIdent, nil, typeNode, val)
			decl.Loc = c.rng(ab.nixNode)
			recDeclNodes := f.NewNodeList([]*ast.Node{decl})
			recDeclNodes.Loc = c.rng(ab.nixNode)
			declList := f.NewVariableDeclarationList(ast.NodeFlagsNone, recDeclNodes)
			declList.Loc = c.rng(ab.nixNode)
			varStmt := f.NewVariableStatement(nil, declList)
			varStmt.Loc = c.rng(ab.nixNode)
			stmts = append(stmts, varStmt)

			retIdent := f.NewIdentifier(ab.keyText)
			retIdent.Loc = ab.keyNode.Loc
			sp := f.NewShorthandPropertyAssignment(nil, retIdent, nil, nil, nil, nil)
			sp.Loc = c.rng(ab.nixNode)
			returnProps = append(returnProps, sp)
		} else if item.inherit != nil {
			child := item.inherit
			switch child.Type() {
			case "inherit":
				// In rec attrsets, inherit names need both a return property
				// and a var declaration. We DON'T use convertInherit because
				// it checks scope — but in a rec, the inherited names ARE in
				// scope (added during the first pass). Instead, we look up
				// the value from the with scope or outer scope directly.
				c.emitRecInherit(child, f, &returnProps, &stmts)
			case "inherit_from":
				for _, prop := range c.convertInheritFrom(child) {
					if prop.Kind == ast.KindPropertyAssignment {
						pa := prop.AsPropertyAssignment()
						name := pa.Name().AsIdentifier().Text
						nameIdent := f.NewIdentifier(name)
						nameIdent.Loc = pa.Name().Loc
						decl := f.NewVariableDeclaration(nameIdent, nil, nil, pa.Initializer)
						decl.Loc = prop.Loc
						recInhNodes := f.NewNodeList([]*ast.Node{decl})
						recInhNodes.Loc = prop.Loc
						declList := f.NewVariableDeclarationList(ast.NodeFlagsNone, recInhNodes)
						declList.Loc = prop.Loc
						varStmt := f.NewVariableStatement(nil, declList)
						varStmt.Loc = prop.Loc
						stmts = append(stmts, varStmt)

						retIdent := f.NewIdentifier(name)
						retIdent.Loc = pa.Name().Loc
						sp := f.NewShorthandPropertyAssignment(nil, retIdent, nil, nil, nil, nil)
						sp.Loc = prop.Loc
						returnProps = append(returnProps, sp)
					}
				}
			}
		}
	}
	c.popScope()

	// Build: return { name1, name2, ... }
	retPropList := f.NewNodeList(returnProps)
	retPropList.Loc = c.rng(n)
	retObj := f.NewObjectLiteralExpression(retPropList, len(returnProps) > 1)
	retObj.Loc = c.rng(n)
	retStmt := f.NewReturnStatement(retObj)
	retStmt.Loc = c.rng(n)
	stmts = append(stmts, retStmt)

	// Build IIFE: (() => { let ...; return { ... }; })()
	stmtList := f.NewNodeList(stmts)
	stmtList.Loc = c.rng(n)
	block := f.NewBlock(stmtList, true)
	block.Loc = c.rng(n)

	paramList := f.NewNodeList([]*ast.Node{})
	paramList.Loc = c.rng(n)

	arrow := f.NewToken(ast.KindEqualsGreaterThanToken)
	arrowPos := int(n.StartByte())
	arrow.Loc = core.NewTextRange(arrowPos, arrowPos+1)

	arrowFn := f.NewArrowFunction(nil, nil, paramList, nil, nil, arrow, block)
	arrowFn.Loc = c.rng(n)

	paren := f.NewParenthesizedExpression(arrowFn)
	paren.Loc = c.rng(n)

	argList := f.NewNodeList([]*ast.Node{})
	argList.Loc = c.rng(n)

	call := f.NewCallExpression(paren, nil, nil, argList, ast.NodeFlagsNone)
	call.Loc = c.rng(n)
	return call
}

// parseBinding extracts the attrpath components and value from a binding node.
// findPrecedingDocType looks for a doc comment with a `# Type` block
// preceding this binding node. Checks:
// 1. Previous siblings within binding_set (for 2nd+ bindings)
// 2. Previous siblings of binding_set in parent (for 1st binding)
// docTypeResult holds the result of searching a doc comment for type info.
type docTypeResult struct {
	nixSig    *NixTypeSignature
	tsTypeStr string
	hasTSType bool
}

func (c *converter) findPrecedingDocType(n *sitter.Node) *docTypeResult {
	if r := c.findCommentBefore(n); r != nil {
		return r
	}
	// If this is the first binding in a binding_set, check parent level.
	// Only do this for the first child to avoid leaking annotations to
	// subsequent bindings.
	parent := n.Parent()
	if parent != nil && parent.Type() == "binding_set" {
		isFirst := true
		for i := 0; i < int(parent.NamedChildCount()); i++ {
			child := parent.NamedChild(i)
			if child.Type() == "binding" || child.Type() == "inherit" || child.Type() == "inherit_from" {
				if child != n {
					isFirst = false
				}
				break
			}
		}
		if isFirst {
			if r := c.findCommentBefore(parent); r != nil {
				return r
			}
		}
	}
	return nil
}

// findCommentBefore searches for a comment node immediately before n
// using PrevSibling to avoid O(n) parent.Child(i) CGO calls.
func (c *converter) findCommentBefore(n *sitter.Node) *docTypeResult {
	for prev := n.PrevSibling(); prev != nil; prev = prev.PrevSibling() {
		if prev.Type() == "comment" {
			text := c.nodeText(prev)
			// Check for @ts: annotations.
			if tsContent, _, ok := extractTSBlock(text); ok {
				// Skip /* @ts: */ blocks that contain declarations (import/export/declare/interface).
				// Those are top-level blocks processed separately, not inline type annotations.
				trimmed := strings.TrimSpace(tsContent)
				if strings.HasPrefix(text, "/* @ts:") && (strings.HasPrefix(trimmed, "import ") ||
					strings.HasPrefix(trimmed, "export ") ||
					strings.HasPrefix(trimmed, "declare ") ||
					strings.HasPrefix(trimmed, "interface ")) {
					return nil
				}
				return &docTypeResult{tsTypeStr: tsContent, hasTSType: true}
			}
			sigs := ExtractDocTypeSignatures(text)
			if len(sigs) > 0 {
				return &docTypeResult{nixSig: sigs[0]}
			}
			return nil
		}
		if prev.IsNamed() {
			return nil
		}
	}
	return nil
}

// splitFunctionType returns (paramType, returnType) when typeNode is a function
// type with at least one typed parameter, and (typeNode, nil) otherwise, so a
// plain type annotation keeps its existing meaning.
func splitFunctionType(typeNode *ast.Node) (*ast.Node, *ast.Node) {
	if typeNode == nil || typeNode.Kind != ast.KindFunctionType {
		return typeNode, nil
	}
	ft := typeNode.AsFunctionTypeNode()
	if ft.Parameters == nil || len(ft.Parameters.Nodes) == 0 {
		return typeNode, nil
	}
	first := ft.Parameters.Nodes[0].AsParameterDeclaration()
	if first.Type == nil {
		return typeNode, nil
	}
	return first.Type, ft.Type
}

// classifyAnnotation decides how a `# @ts:` type applies to a formals lambda.
// A literal function type is split into (param, return) by splitFunctionType.
//
// A bare type reference (e.g. `# @ts: Module`) is ambiguous at parse time: it
// might be today's "whole parameter type" annotation (`# @ts: Nixpkgs`, a
// plain interface) or an alias to a function type, and the parser has no
// symbol table to tell which. So it's rewritten as a conditional type over
// its own text, deferring "is it a function type" to the checker: `T extends
// (arg: infer A) => any ? A : T` for the parameter, `T extends (arg: any) =>
// infer R ? R : any` for the return. When T isn't a function type, both fall
// through to their else branch (T itself for the parameter, `any` for the
// return), so non-function references are unaffected. Single parameter
// because a nix formals lambda has exactly one, and it avoids depending on
// `Array` from lib (the nixtest harness runs with noLib).
//
// The synthesized text is longer than the annotation it replaces, so it's
// parsed via parseTSTypeExpressionAt (collapses every node onto loc) rather
// than parseTSTypeExpression (which would offset trailing nodes past loc,
// and on a short file past end-of-file -- see parseTSTypeExpressionAt).
//
// A literal function type has the same hazard: typeNode arrived offset so
// that its first character sits at loc, which puts R (and the tail of a long
// A) past the formals by the annotation's own width. Neither half has a true
// location inside the formals, so the whole annotation is collapsed onto loc
// before splitting, matching what the reference branch gets.
func (c *converter) classifyAnnotation(tsTypeStr string, typeNode *ast.Node, loc core.TextRange) (paramType, returnType *ast.Node) {
	if typeNode == nil {
		return nil, nil
	}
	if typeNode.Kind == ast.KindFunctionType {
		setAllPositions(typeNode, loc)
		return splitFunctionType(typeNode)
	}
	if typeNode.Kind == ast.KindTypeReference {
		paramType = c.parseTSTypeExpressionAt(
			tsTypeStr+" extends (arg: infer __TypenixArg) => any ? __TypenixArg : "+tsTypeStr,
			loc,
		)
		returnType = c.parseTSTypeExpressionAt(
			tsTypeStr+" extends (arg: any) => infer __TypenixRet ? __TypenixRet : any",
			loc,
		)
		if paramType == nil {
			// Conditional type failed to parse (shouldn't happen for a valid
			// reference); fall back to today's behavior rather than losing typing.
			paramType = typeNode
		}
		return paramType, returnType
	}
	return typeNode, nil
}

// isTopLevelLambda reports whether fnNode is the file's top-level lambda: the
// root's first non-comment expression (rootLambdaNode, set once in
// ParseNixSourceFile), when that expression is itself a function_expression.
// This is the single predicate both topLevelSig and impliedSignature gate on,
// so neither can land on a nested lambda's formals just because it happens to
// be the first one converted.
func (c *converter) isTopLevelLambda(fnNode *sitter.Node) bool {
	return c.rootLambdaNode != nil && fnNode != nil && c.rootLambdaNode.Equal(fnNode)
}

// impliedAnnotationFor synthesizes a `# @ts: <impliedSignature>` annotation
// for the file's top-level lambda when it has no explicit annotation of its
// own and topLevelSig (the `::` doc comment) didn't already claim the slot,
// so tsconfig's `typenix.signatures` glob (Task 2) and the in-file `# @ts:`
// comment (Task 1) go through the exact same classifyAnnotation/
// splitFunctionType path and cannot drift apart.
func (c *converter) impliedAnnotationFor(isTopLevel bool, loc core.TextRange) (paramType, returnType *ast.Node) {
	if !isTopLevel || c.impliedSignature == "" {
		return nil, nil
	}
	return c.classifyAnnotation(c.impliedSignature, c.parseTSTypeExpression(c.impliedSignature, loc), loc)
}

// parseTSTypeExpression parses a TypeScript type expression string into an AST type node.
// It wraps the expression as "let _: TYPE = 0;", parses it, and extracts the type.
func (c *converter) parseTSTypeExpression(typeExpr string, loc core.TextRange) *ast.Node {
	typeNode := c.parseTSTypeExpressionRaw(typeExpr)
	if typeNode == nil {
		return nil
	}
	offsetPositions(typeNode, loc.Pos()-typeNode.Pos())
	return typeNode
}

// parseTSTypeExpressionAt is like parseTSTypeExpression but collapses every
// node of the parsed type onto exactly loc instead of preserving the parsed
// text's own layout shifted into place. Use it when typeExpr is synthesized
// and doesn't correspond 1:1 to the source at loc (e.g. classifyAnnotation's
// conditional-type rewrite, which is much longer than the annotation it
// stands for): offsetPositions would place trailing nodes past loc, and on a
// short file past end-of-file, which panics deep in the checker's
// error-range computation.
func (c *converter) parseTSTypeExpressionAt(typeExpr string, loc core.TextRange) *ast.Node {
	typeNode := c.parseTSTypeExpressionRaw(typeExpr)
	if typeNode == nil {
		return nil
	}
	setAllPositions(typeNode, loc)
	return typeNode
}

// parseTSTypeExpressionRaw parses typeExpr (wrapped as "let _: TYPE = 0;")
// and returns the resulting type node with its parser-assigned positions,
// unadjusted. Callers must reposition it before use.
func (c *converter) parseTSTypeExpressionRaw(typeExpr string) *ast.Node {
	wrapper := "let _: " + typeExpr + " = 0;"
	tsOpts := ast.SourceFileParseOptions{FileName: "/_type.ts", Path: "/_type.ts"}
	tsSF := tsparser.ParseSourceFile(tsOpts, wrapper, core.ScriptKindTS)
	if len(tsSF.Statements.Nodes) == 0 {
		return nil
	}
	stmt := tsSF.Statements.Nodes[0]
	if stmt.Kind != ast.KindVariableStatement {
		return nil
	}
	declList := stmt.AsVariableStatement().DeclarationList
	if declList == nil || len(declList.AsVariableDeclarationList().Declarations.Nodes) == 0 {
		return nil
	}
	decl := declList.AsVariableDeclarationList().Declarations.Nodes[0]
	return decl.AsVariableDeclaration().Type
}

// offsetPositions shifts all node Loc positions by a fixed offset,
// preserving the relative structure from the TS parser. This is
// important for compound types like any[] where parent and child
// nodes need distinct ranges for the checker to interpret correctly.
func offsetPositions(node *ast.Node, offset int) {
	if node == nil {
		return
	}
	node.Loc = core.NewTextRange(node.Pos()+offset, node.End()+offset)
	node.ForEachChild(func(child *ast.Node) bool {
		offsetPositions(child, offset)
		return false
	})
}

// setAllPositions recursively sets the Loc on all nodes to the given range.
func setAllPositions(node *ast.Node, loc core.TextRange) {
	if node == nil {
		return
	}
	node.Loc = loc
	node.ForEachChild(func(child *ast.Node) bool {
		setAllPositions(child, loc)
		return false
	})
}

func (c *converter) parseBinding(n *sitter.Node) *attrBinding {
	attrPath := findChild(n, "attrpath")
	if attrPath == nil {
		return nil
	}

	var valueNode *sitter.Node
	var trailingDot *sitter.Node // ERROR node containing "." after the value
	for i := int(n.NamedChildCount()) - 1; i >= 0; i-- {
		child := n.NamedChild(i)
		if child.Type() == "attrpath" || child.Type() == "comment" {
			continue
		}
		// Incomplete select: `x.` parses as variable_expression followed by ERROR ".".
		// Skip the ERROR "." and use the expression before it as the value.
		if child.Type() == "ERROR" && trailingDot == nil && valueNode == nil {
			errText := c.source[child.StartByte():child.EndByte()]
			if errText == "." {
				trailingDot = child
				continue
			}
		}
		valueNode = child
		break
	}
	if valueNode == nil {
		return nil
	}

	parts := c.attrpathParts(attrPath)
	if len(parts) == 0 {
		return nil
	}

	value := c.convertNode(valueNode)

	// Incomplete select: `x.` → emit `obj.` with placeholder for completions.
	if trailingDot != nil {
		f := c.factory
		placeholder := f.NewIdentifier("")
		placeholder.Loc = core.NewTextRange(int(trailingDot.EndByte()), int(trailingDot.EndByte()))
		dotToken := f.NewToken(ast.KindDotToken)
		dotToken.Loc = core.NewTextRange(int(trailingDot.StartByte()), int(trailingDot.EndByte()))
		pa := f.NewPropertyAccessExpression(value, dotToken, placeholder, ast.NodeFlagsNone)
		pa.Loc = core.NewTextRange(value.Pos(), int(trailingDot.EndByte()))
		value = pa
	}

	// Extract key text for grouping
	keyText := ""
	origKeyText := ""
	if parts[0].Kind == ast.KindIdentifier {
		keyText = parts[0].AsIdentifier().Text
		// Get original (unsanitized) text from the sitter node.
		if attrPath.NamedChildCount() > 0 {
			origKeyText = c.nodeText(attrPath.NamedChild(0))
		}
		if origKeyText == "" {
			origKeyText = keyText
		}
	} else {
		// Computed property — can't merge, use unique key
		keyText = c.nodeText(attrPath)
		origKeyText = keyText
	}

	// Look for a preceding doc comment with type signature.
	// Use attrpath range (not full binding) for TS type annotations so the
	// type annotation nodes don't span the entire body and swallow hover.
	var typeSig *NixTypeSignature
	var tsTypeNode *ast.Node
	if r := c.findPrecedingDocType(n); r != nil {
		if r.hasTSType {
			tsTypeNode = c.parseTSTypeExpression(r.tsTypeStr, c.rng(attrPath))
		} else {
			typeSig = r.nixSig
		}
	}

	return &attrBinding{
		keyText:     keyText,
		origKeyText: origKeyText,
		keyNode:     parts[0],
		rest:        parts[1:],
		value:       value,
		nixNode:         n,
		valueSitterNode: valueNode,
		typeSig:         typeSig,
		tsTypeNode:      tsTypeNode,
	}
}

func (c *converter) attrpathParts(n *sitter.Node) []*ast.Node {
	return c.attrpathPartsWithSanitizer(n, sanitizeIdentifier)
}

func (c *converter) attrpathPartsForAccess(n *sitter.Node) []*ast.Node {
	return c.attrpathPartsWithSanitizer(n, sanitizeIdentifier)
}

func (c *converter) attrpathPartsWithSanitizer(n *sitter.Node, sanitize func(string) string) []*ast.Node {
	f := c.factory
	var parts []*ast.Node
	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		switch child.Type() {
		case "identifier":
			text := c.nodeText(child)
			id := f.NewIdentifier(sanitize(text))
			id.Loc = c.rng(child)
			parts = append(parts, id)
		case "string_expression":
			hasInterpolation := false
			for j := 0; j < int(child.NamedChildCount()); j++ {
				if child.NamedChild(j).Type() == "interpolation" {
					hasInterpolation = true
					break
				}
			}
			if hasInterpolation {
				expr := c.convertNode(child)
				cp := f.NewComputedPropertyName(expr)
				cp.Loc = c.rng(child)
				parts = append(parts, cp)
			} else {
				text := strings.Trim(c.nodeText(child), "\"")
				id := f.NewIdentifier(sanitize(text))
				id.Loc = c.rng(child)
				parts = append(parts, id)
			}
		case "interpolation":
			if child.NamedChildCount() > 0 {
				expr := c.convertNode(child.NamedChild(0))
				strType := f.NewKeywordTypeNode(ast.KindStringKeyword)
				strType.Loc = c.rng(child)
				asExpr := f.NewAsExpression(expr, strType)
				asExpr.Loc = c.rng(child)
				cp := f.NewComputedPropertyName(asExpr)
				cp.Loc = c.rng(child)
				parts = append(parts, cp)
			}
		}
	}
	return parts
}

// convertInherit converts `inherit x y;` to shorthand properties.
// If a name is not in lexical scope but a `with` expression is active,
// emit `x: withExpr.x` instead of the shorthand `{ x }`.
func (c *converter) convertInherit(n *sitter.Node) []*ast.Node {
	f := c.factory
	var props []*ast.Node

	emitInheritProp := func(child *sitter.Node) {
		name := strings.Trim(c.nodeText(child), "\"")
		safeName := sanitizeIdentifier(name)
		if !c.inScope(name) && !c.inScope(safeName) {
			if withExpr := c.activeWith(); withExpr != nil {
				// Emit x: (withExpr as any).x
				nameId := f.NewIdentifier(safeName)
				nameId.Loc = c.rng(child)
				accessId := f.NewIdentifier(safeName)
				accessId.Loc = c.rng(child)
				anyType := f.NewKeywordTypeNode(ast.KindAnyKeyword)
				anyType.Loc = c.rng(child)
				asAny := f.NewAsExpression(withExpr, anyType)
				asAny.Loc = c.rng(child)
				access := f.NewPropertyAccessExpression(asAny, nil, accessId, ast.NodeFlagsNone)
				access.Loc = c.rng(child)
				pa := f.NewPropertyAssignment(nil, nameId, nil, nil, access)
				pa.Loc = c.rng(child)
				props = append(props, pa)
				return
			}
		}
		ident := f.NewIdentifier(safeName)
		ident.Loc = c.rng(child)
		sp := f.NewShorthandPropertyAssignment(nil, ident, nil, nil, nil, nil)
		sp.Loc = c.rng(child)
		props = append(props, sp)
	}

	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		switch child.Type() {
		case "identifier", "variable_expression":
			emitInheritProp(child)
		case "inherited_attrs":
			// Descend into inherited_attrs to find the identifiers.
			for j := 0; j < int(child.NamedChildCount()); j++ {
				attr := child.NamedChild(j)
				if attr.Type() == "identifier" || attr.Type() == "variable_expression" || attr.Type() == "string_expression" {
					emitInheritProp(attr)
				}
			}
		}
	}
	return props
}

// emitRecInherit handles `inherit x y;` inside a rec attrset.
// Unlike convertInherit, it temporarily pops the rec scope to check
// whether names are in the OUTER scope or need the `with` expression.
// It emits both return properties and var declarations.
func (c *converter) emitRecInherit(n *sitter.Node, f *ast.NodeFactory, returnProps *[]*ast.Node, stmts *[]*ast.Node) {
	emitName := func(child *sitter.Node) {
		name := strings.Trim(c.nodeText(child), "\"")
		safeName := sanitizeIdentifier(name)

		// Temporarily pop the rec scope to check outer scope/with.
		recScope := c.popScopeReturn()

		var value *ast.Node
		if withExpr := c.activeWith(); withExpr != nil && !c.inScope(name) && !c.inScope(safeName) {
			// Look up from with scope.
			accessId := f.NewIdentifier(safeName)
			accessId.Loc = c.rng(child)
			anyType := f.NewKeywordTypeNode(ast.KindAnyKeyword)
			anyType.Loc = c.rng(child)
			asAny := f.NewAsExpression(withExpr, anyType)
			asAny.Loc = c.rng(child)
			value = f.NewPropertyAccessExpression(asAny, nil, accessId, ast.NodeFlagsNone)
			value.Loc = c.rng(child)
		} else {
			// In outer scope — use the variable.
			varRef := f.NewIdentifier(safeName)
			varRef.Loc = c.rng(child)
			value = varRef
		}

		// Restore rec scope.
		c.pushScopeWith(recScope)

		nameId := f.NewIdentifier(safeName)
		nameId.Loc = c.rng(child)

		// Return property.
		pa := f.NewPropertyAssignment(nil, nameId, nil, nil, value)
		pa.Loc = c.rng(child)
		*returnProps = append(*returnProps, pa)

		// Var declaration for other rec bindings to reference.
		varNameId := f.NewIdentifier(safeName)
		varNameId.Loc = c.rng(child)
		anyType := f.NewKeywordTypeNode(ast.KindAnyKeyword)
		anyType.Loc = c.rng(child)
		decl := f.NewVariableDeclaration(varNameId, nil, anyType, value)
		decl.Loc = c.rng(child)
		inhNodes := f.NewNodeList([]*ast.Node{decl})
		inhNodes.Loc = c.rng(child)
		declList := f.NewVariableDeclarationList(ast.NodeFlagsNone, inhNodes)
		declList.Loc = c.rng(child)
		varStmt := f.NewVariableStatement(nil, declList)
		varStmt.Loc = c.rng(child)
		*stmts = append(*stmts, varStmt)
	}

	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		switch child.Type() {
		case "identifier", "variable_expression":
			emitName(child)
		case "inherited_attrs":
			for j := 0; j < int(child.NamedChildCount()); j++ {
				attr := child.NamedChild(j)
				if attr.Type() == "identifier" || attr.Type() == "string_expression" {
					emitName(attr)
				}
			}
		}
	}
}

// convertInheritFrom converts `inherit (expr) x y;` to property assignments.
// Each property gets its own re-converted source expression to avoid AST node
// sharing, which confuses the checker's parent chain analysis.
func (c *converter) convertInheritFrom(n *sitter.Node) []*ast.Node {
	f := c.factory
	var props []*ast.Node

	// Find the source expression sitter node (first child that isn't inherited_attrs or comment)
	var srcSitterNode *sitter.Node
	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		if child.Type() == "comment" || child.Type() == "inherited_attrs" {
			continue
		}
		srcSitterNode = child
		break
	}
	if srcSitterNode == nil {
		return nil
	}

	// Collect names from inherited_attrs (or direct identifier children)
	firstProp := true
	emitProp := func(child *sitter.Node) {
		name := c.nodeText(child)
		// Strip quotes from string_expression nodes like "or"
		name = strings.Trim(name, "\"")
		nameId := f.NewIdentifier(sanitizeIdentifier(name))
		nameId.Loc = c.rng(child)
		accessId := f.NewIdentifier(sanitizeIdentifier(name))
		accessId.Loc = c.rng(child)
		// Re-convert srcExpr for each property to avoid sharing AST nodes.
		srcExpr := c.convertNode(srcSitterNode)
		// Ensure srcExpr Loc points to the source expression in the nix source
		// so hover/go-to-definition works on `inherit (x) y` — hovering `x`.
		srcExpr.Loc = c.rng(srcSitterNode)
		access := f.NewPropertyAccessExpression(srcExpr, nil, accessId, ast.NodeFlagsNone)
		if firstProp {
			// First PA spans from source expr to inherited name so that
			// hovering the source expression (x in `inherit (x) y z`) works.
			access.Loc = core.NewTextRange(c.rng(srcSitterNode).Pos(), c.rng(child).End())
			pa := f.NewPropertyAssignment(nil, nameId, nil, nil, access)
			pa.Loc = core.NewTextRange(c.rng(srcSitterNode).Pos(), c.rng(child).End())
			props = append(props, pa)
			firstProp = false
		} else {
			// Subsequent PAs span just the inherited name to avoid overlapping
			// with siblings (which confuses hover/go-to-definition).
			access.Loc = c.rng(child)
			pa := f.NewPropertyAssignment(nil, nameId, nil, nil, access)
			pa.Loc = c.rng(child)
			props = append(props, pa)
		}
	}

	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		switch child.Type() {
		case "identifier", "variable_expression":
			if child != srcSitterNode { // skip the source expr
				emitProp(child)
			}
		case "inherited_attrs":
			for j := 0; j < int(child.NamedChildCount()); j++ {
				attr := child.NamedChild(j)
				if attr.Type() == "identifier" || attr.Type() == "string_expression" {
					emitProp(attr)
				}
			}
		}
	}
	return props
}

// convertLet: for v0 just emit the body expression.
// collectLetStatements walks a let_expression (and any nested let chain),
// collecting const declarations for each binding. Returns the statements
// and the terminal body sitter node.
func (c *converter) collectLetStatements(n *sitter.Node) ([]*ast.Node, *sitter.Node) {
	f := c.factory
	var stmts []*ast.Node

	// Find bindings and body in this let_expression.
	// Group bindings by top-level key to merge dotted attrpaths.
	var bodyNode *sitter.Node

	letGroups := make(map[string][]attrBinding)
	var letOrderedKeys []string
	var letInheritNodes []*sitter.Node

	// First pass: collect path bindings so they're available when converting
	// other bindings (e.g., `result = import path` needs to know path's value).
	c.walkBindings(n, func(child *sitter.Node) {
		if child.Type() == "binding" {
			attrPath := findChild(child, "attrpath")
			if attrPath == nil {
				return
			}
			parts := c.attrpathParts(attrPath)
			if len(parts) != 1 || parts[0].Kind != ast.KindIdentifier {
				return
			}
			// Find the value node (last non-attrpath, non-comment named child).
			var valueNode *sitter.Node
			for i := int(child.NamedChildCount()) - 1; i >= 0; i-- {
				ch := child.NamedChild(i)
				if ch.Type() != "attrpath" && ch.Type() != "comment" {
					valueNode = ch
					break
				}
			}
			_ = valueNode // path tracking now handled by __import brand on path expressions
		}
	})

	// Pre-scan for class annotations on bindings.
	// These bindings are handled specially — the lambda inside their value
	// is converted to a class declaration instead of an arrow function.
	classBindings := make(map[string]string) // nix binding key → class name
	classBindingNodes := make(map[string]*sitter.Node) // nix binding key → raw binding node
	c.walkBindings(n, func(child *sitter.Node) {
		if child.Type() != "binding" {
			return
		}
		if r := c.findPrecedingDocType(child); r != nil && r.hasTSType {
			if className, ok := extractClassAnnotation(r.tsTypeStr); ok {
				attrPath := findChild(child, "attrpath")
				if attrPath != nil && attrPath.NamedChildCount() > 0 {
					first := attrPath.NamedChild(0)
					if first.Type() == "identifier" {
						key := sanitizeIdentifier(c.nodeText(first))
						classBindings[key] = className
						classBindingNodes[key] = child
					}
				}
			}
		}
	})

	// Second pass: process all bindings in source order (including inherit/inherit_from).
	// This preserves the original declaration order so that forward references
	// don't cause TS2454 "used before being assigned" errors.
	c.walkBindings(n, func(child *sitter.Node) {
		switch child.Type() {
		case "binding":
			// Skip class-annotated bindings — handled separately below.
			attrPath := findChild(child, "attrpath")
			if attrPath != nil && attrPath.NamedChildCount() > 0 {
				first := attrPath.NamedChild(0)
				if first.Type() == "identifier" {
					key := sanitizeIdentifier(c.nodeText(first))
					if _, isClass := classBindings[key]; isClass {
						// Record position for ordering, but don't parse.
						if _, seen := letGroups[key]; !seen {
							letGroups[key] = nil // placeholder
							letOrderedKeys = append(letOrderedKeys, key)
						}
						return
					}
				}
			}

			ab := c.parseBinding(child)
			if ab == nil {
				return
			}
			// For now, don't group dotted attrpaths — emit each binding directly.
			// Grouping is handled by checking if this key was already seen.
			if _, seen := letGroups[ab.keyText]; seen {
				// Additional binding for same key — accumulate for merged object.
				letGroups[ab.keyText] = append(letGroups[ab.keyText], *ab)
				return
			}
			letGroups[ab.keyText] = []attrBinding{*ab}
			letOrderedKeys = append(letOrderedKeys, ab.keyText)
			// Don't emit yet — wait until we've collected all bindings for this key.
			// We'll do a deferred emit pass below.
		case "inherit":
			letInheritNodes = append(letInheritNodes, child)
		case "inherit_from":
			letInheritNodes = append(letInheritNodes, child)
		}
	})

	// Now emit everything in source order. We need to interleave regular bindings
	// and inherit nodes based on their position in the source.
	type letItem struct {
		binding  *string      // non-nil → emit binding group for this key
		inherit  *sitter.Node // non-nil → emit inherit/inherit_from
		startPos uint32       // source position for ordering
	}
	var items []letItem

	for _, key := range letOrderedKeys {
		bindings := letGroups[key]
		pos := uint32(0)
		if len(bindings) > 0 && bindings[0].nixNode != nil {
			pos = bindings[0].nixNode.StartByte()
		} else if nixNode, ok := classBindingNodes[key]; ok {
			pos = nixNode.StartByte()
		}
		k := key
		items = append(items, letItem{binding: &k, startPos: pos})
	}
	for _, child := range letInheritNodes {
		items = append(items, letItem{inherit: child, startPos: child.StartByte()})
	}
	// Sort by source position to preserve original order.
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].startPos < items[j-1].startPos; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}

	for _, item := range items {
		if item.binding != nil {
			key := *item.binding

			// Check for class-annotated binding.
			if _, isClass := classBindings[key]; isClass {
				nixNode := classBindingNodes[key]
				// Find the value node (last non-attrpath, non-comment named child).
				var valueNode *sitter.Node
				for i := int(nixNode.NamedChildCount()) - 1; i >= 0; i-- {
					ch := nixNode.NamedChild(i)
					if ch.Type() != "attrpath" && ch.Type() != "comment" {
						valueNode = ch
						break
					}
				}
				if valueNode != nil {
					lambdaNode := findLambdaInApplyChain(valueNode)
					if lambdaNode != nil {
						// Convert the lambda to a class expression.
						classExpr := c.convertClassFromLambda(lambdaNode, classBindings[key])

						// Convert the full value expression, replacing the lambda
						// with the class. The outer function (e.g. makeExtensible_)
						// should be typed as `<T>(rattrs: new () => T) => T` so it
						// accepts a class constructor and returns the instance type.
						// This preserves the outer call chain for hover/go-to-def.
						fullValue := c.convertApplyChainWithClassReplacement(valueNode, lambdaNode, classExpr)

						c.addToScope(key)
						attrPathNode := findChild(nixNode, "attrpath")
						nameIdent := f.NewIdentifier(key)
						if attrPathNode != nil {
							nameIdent.Loc = c.rng(attrPathNode)
						} else {
							nameIdent.Loc = c.rng(nixNode)
						}
						decl := f.NewVariableDeclaration(nameIdent, nil, nil, fullValue)
						decl.Loc = c.rng(nixNode)
						declNodes := f.NewNodeList([]*ast.Node{decl})
						declNodes.Loc = c.rng(nixNode)
						declList := f.NewVariableDeclarationList(ast.NodeFlagsNone, declNodes)
						declList.Loc = c.rng(nixNode)
						varStmt := f.NewVariableStatement(nil, declList)
						varStmt.Loc = c.rng(nixNode)
						stmts = append(stmts, varStmt)
						continue
					}


				}
			}

			bindings := letGroups[key]
			if len(bindings) == 0 {
				continue // skip if somehow empty (shouldn't happen)
			}
			ab := bindings[0]

			var val *ast.Node
			var typeNode *ast.Node
			if len(bindings) == 1 && len(bindings[0].rest) == 0 {
				// Use doc comment type annotation if available.
				if ab.tsTypeNode != nil {
					typeNode = ab.tsTypeNode
					// Wrap body with `as any` to suppress type errors while
					// keeping the body alive for hover/go-to-definition.
					anyKw := f.NewKeywordTypeNode(ast.KindAnyKeyword)
					anyKw.Loc = c.rng(ab.nixNode)
					val = f.NewAsExpression(ab.value, anyKw)
					val.Loc = c.rng(ab.nixNode)
				} else if ab.typeSig != nil {
					typeNode = c.nixSigToTypeNode(ab.typeSig, c.rng(ab.nixNode), ab.valueSitterNode)
					// Wrap body with `as any` to suppress type errors while
					// keeping the body alive for hover/go-to-definition.
					anyKw2 := f.NewKeywordTypeNode(ast.KindAnyKeyword)
					anyKw2.Loc = c.rng(ab.nixNode)
					val = f.NewAsExpression(ab.value, anyKw2)
					val.Loc = c.rng(ab.nixNode)
				} else {
					val = ab.value
				}
			} else {
				val = c.mergeBindings(bindings)
			}

			nameIdent := f.NewIdentifier(ab.keyText)
			nameIdent.Loc = ab.keyNode.Loc
			c.addToScope(ab.keyText)

			// Let TS infer types from initializers; type annotations override.
			decl := f.NewVariableDeclaration(nameIdent, nil, typeNode, val)
			decl.Loc = c.rng(ab.nixNode)
			declNodes := f.NewNodeList([]*ast.Node{decl})
			declNodes.Loc = c.rng(ab.nixNode)
			declList := f.NewVariableDeclarationList(ast.NodeFlagsNone, declNodes)
			declList.Loc = c.rng(ab.nixNode)
			varStmt := f.NewVariableStatement(nil, declList)
			varStmt.Loc = c.rng(ab.nixNode)
			stmts = append(stmts, varStmt)
		} else if item.inherit != nil {
			child := item.inherit
			switch child.Type() {
			case "inherit":
				for _, prop := range c.convertInherit(child) {
					if prop.Kind == ast.KindShorthandPropertyAssignment {
						_ = prop
					}
				}
			case "inherit_from":
				for _, prop := range c.convertInheritFrom(child) {
					if prop.Kind == ast.KindPropertyAssignment {
						pa := prop.AsPropertyAssignment()
						name := pa.Name().AsIdentifier().Text
						nameIdent := f.NewIdentifier(name)
						nameIdent.Loc = pa.Name().Loc
						c.addToScope(name)
						decl := f.NewVariableDeclaration(nameIdent, nil, nil, pa.Initializer)
						decl.Loc = prop.Loc
						letInhNodes := f.NewNodeList([]*ast.Node{decl})
						letInhNodes.Loc = prop.Loc
						declList := f.NewVariableDeclarationList(ast.NodeFlagsNone, letInhNodes)
						declList.Loc = prop.Loc
						varStmt := f.NewVariableStatement(nil, declList)
						varStmt.Loc = prop.Loc
						stmts = append(stmts, varStmt)
					}
				}
			}
		}
	}

	// Find the body (last named child that isn't a binding/inherit/comment)
	for i := int(n.NamedChildCount()) - 1; i >= 0; i-- {
		child := n.NamedChild(i)
		if child.Type() != "binding_set" && child.Type() != "binding" &&
			child.Type() != "inherit" && child.Type() != "inherit_from" &&
			child.Type() != "comment" {
			bodyNode = child
			break
		}
	}

	// Each let_expression gets its own IIFE — no flattening.
	// Nested lets in the body will be converted by convertLet as separate IIFEs.
	return stmts, bodyNode
}

// convertLet converts `let x = ...; in body` to an IIFE:
// (() => { const x = ...; return body; })()
func (c *converter) convertLet(n *sitter.Node) *ast.Node {
	f := c.factory
	c.pushScope()
	stmts, bodyNode := c.collectLetStatements(n)

	var bodyExpr *ast.Node
	if bodyNode != nil {
		bodyExpr = c.convertNode(bodyNode)
	} else {
		bodyExpr = c.at(f.NewIdentifier("undefined"), n)
	}
	c.popScope()

	retStmt := f.NewReturnStatement(bodyExpr)
	retStmt.Loc = bodyExpr.Loc
	stmts = append(stmts, retStmt)

	stmtList := f.NewNodeList(stmts)
	stmtList.Loc = c.rng(n)
	block := f.NewBlock(stmtList, true)
	block.Loc = c.rng(n)

	// Empty params
	paramList := f.NewNodeList([]*ast.Node{})
	paramList.Loc = c.rng(n)

	arrow := f.NewToken(ast.KindEqualsGreaterThanToken)
	arrowPos := int(n.StartByte())
	arrow.Loc = core.NewTextRange(arrowPos, arrowPos+1)

	arrowFn := f.NewArrowFunction(nil, nil, paramList, nil, nil, arrow, block)
	arrowFn.Loc = c.rng(n)

	paren := f.NewParenthesizedExpression(arrowFn)
	paren.Loc = c.rng(n)

	argList := f.NewNodeList([]*ast.Node{})
	argList.Loc = c.rng(n)

	call := f.NewCallExpression(paren, nil, nil, argList, ast.NodeFlagsNone)
	call.Loc = c.rng(n)
	return call
}

// convertIf converts `if cond then a else b` to `cond ? a : b`.
func (c *converter) convertIf(n *sitter.Node) *ast.Node {
	f := c.factory
	named := namedChildren(n)
	if len(named) < 3 {
		return c.at(f.NewIdentifier("undefined"), n)
	}
	cond := c.convertNode(named[0])
	then := c.convertNode(named[1])
	else_ := c.convertNode(named[2])

	qToken := f.NewToken(ast.KindQuestionToken)
	qToken.Loc = c.rng(named[0])
	cToken := f.NewToken(ast.KindColonToken)
	cToken.Loc = c.rng(named[1])

	return f.NewConditionalExpression(cond, qToken, then, cToken, else_)
}

// isBareNixImport checks whether a tree-sitter node represents the builtin `import`
// or `builtins.import`, verifying that neither name has been shadowed in scope.
func (c *converter) isBareNixImport(n *sitter.Node) bool {
	// Only bare `import` needs special handling (it's a keyword in TS).
	// `builtins.import` is a normal method call — the conditional type on
	// builtins.import extracts the __import brand from the path argument.
	return n.Type() == "variable_expression" && c.nodeText(n) == "import" &&
		!c.inScope("import") && !c.inScope(sanitizeIdentifier("import"))
}

// isNixBuiltin checks whether a tree-sitter node represents a builtin function
// (e.g. `throw` or `builtins.throw`), verifying the name isn't shadowed in scope.
func (c *converter) isNixBuiltin(n *sitter.Node, name string) bool {
	if n.Type() == "variable_expression" && c.nodeText(n) == name &&
		!c.inScope(name) && !c.inScope(sanitizeIdentifier(name)) {
		return true
	}
	if n.Type() == "select_expression" {
		named := namedChildren(n)
		if len(named) >= 2 &&
			named[0].Type() == "variable_expression" && c.nodeText(named[0]) == "builtins" {
			if named[1].Type() == "attrpath" {
				parts := namedChildren(named[1])
				if len(parts) == 1 && parts[0].Type() == "identifier" && c.nodeText(parts[0]) == name {
					return true
				}
			}
		}
	}
	return false
}

// convertBuiltinCall converts `name arg` or `builtins.name arg` to `builtins.name(arg)`.
func (c *converter) convertBuiltinCall(n *sitter.Node, named []*sitter.Node, name string) *ast.Node {
	f := c.factory
	builtinsId := f.NewIdentifier("builtins")
	builtinsId.Loc = c.rng(named[0])
	nameId := f.NewIdentifier(name)
	nameId.Loc = c.rng(named[0])
	fn := f.NewPropertyAccessExpression(builtinsId, nil, nameId, ast.NodeFlagsNone)
	fn.Loc = c.rng(named[0])

	arg := c.convertNode(named[1])
	if arg == nil {
		arg = c.at(f.NewIdentifier("undefined"), named[1])
	}
	argList := f.NewNodeList([]*ast.Node{arg})
	argList.Loc = c.rng(named[1])
	call := f.NewCallExpression(fn, nil, nil, argList, ast.NodeFlagsNone)
	call.Loc = c.rng(n)
	return call
}

// convertApply converts `f x` to `f(x)`.
// Special case: `import ./foo.nix` and `builtins.import ./foo.nix` are converted to
// `undefined as unknown as import("./foo.nix")["default"]` so that the TypeScript
// checker resolves the imported module's type without any helper functions.
func (c *converter) convertApply(n *sitter.Node) *ast.Node {
	f := c.factory
	named := namedChildren(n)
	if len(named) < 2 {
		return c.at(f.NewIdentifier("undefined"), n)
	}

	// Detect import / builtins.import
	if c.isBareNixImport(named[0]) {
		return c.convertNixImport(n, named)
	}

	// Detect `throw expr` → `builtins.throw(expr)`
	if c.isNixBuiltin(named[0], "throw") {
		return c.convertBuiltinCall(n, named, "throw")
	}

	fn := c.convertNode(named[0])
	arg := c.convertNode(named[1])
	if fn == nil {
		fn = c.at(f.NewIdentifier("undefined"), named[0])
	}
	if arg == nil {
		arg = c.at(f.NewIdentifier("undefined"), named[1])
	}

	argList := f.NewNodeList([]*ast.Node{arg})
	argList.Loc = c.rng(named[1])

	return f.NewCallExpression(fn, nil, nil, argList, ast.NodeFlagsNone)
}

// extractClassAnnotation checks if a TS type block content is a class directive.
// Returns (className, true) for "class Foo" directives, ("", false) otherwise.
func extractClassAnnotation(tsType string) (string, bool) {
	trimmed := strings.TrimSpace(tsType)
	if trimmed == "class" {
		return "", true
	}
	if strings.HasPrefix(trimmed, "class ") {
		name := strings.TrimSpace(strings.TrimPrefix(trimmed, "class "))
		return name, true
	}
	return "", false
}

// findLambdaInApplyChain walks into nested apply_expressions to find
// the innermost function_expression argument. For example:
//   makeExtensible' (self: ...) → returns the function_expression for `self: ...`
//   f a b (self: ...) → returns the function_expression for `self: ...`
func findLambdaInApplyChain(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	if n.Type() == "function_expression" {
		return n
	}
	if n.Type() == "apply_expression" {
		named := namedChildren(n)
		if len(named) >= 2 {
			// Check the argument first (more likely to be the lambda)
			if lambda := findLambdaInApplyChain(named[1]); lambda != nil {
				return lambda
			}
			// Then check the function position (for nested applies)
			return findLambdaInApplyChain(named[0])
		}
	}
	if n.Type() == "parenthesized_expression" {
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			if child.Type() != "comment" {
				return findLambdaInApplyChain(child)
			}
		}
	}
	return nil
}

// convertApplyChainWithClassReplacement converts an apply chain (e.g. makeExtensible_ (self: {...}))
// preserving the outer function calls but replacing the lambda node with classNewExpr.
// This keeps makeExtensible_ in the AST for hover/go-to-definition.
func (c *converter) convertApplyChainWithClassReplacement(n *sitter.Node, lambdaNode *sitter.Node, classNewExpr *ast.Node) *ast.Node {
	if n == nil {
		return classNewExpr
	}
	// If this IS the lambda node, return the class replacement.
	if n == lambdaNode {
		return classNewExpr
	}
	// Unwrap parenthesized_expression transparently.
	if n.Type() == "parenthesized_expression" {
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			if child.Type() != "comment" {
				return c.convertApplyChainWithClassReplacement(child, lambdaNode, classNewExpr)
			}
		}
		return classNewExpr
	}
	// For apply_expression: convert the function part normally, recurse into
	// the argument that contains the lambda.
	if n.Type() == "apply_expression" {
		named := namedChildren(n)
		if len(named) >= 2 {
			fnNode := named[0]
			argNode := named[1]
			// Check which side contains the lambda.
			if findLambdaInApplyChain(argNode) != nil {
				// Lambda is in the argument — convert function normally, recurse arg.
				fnExpr := c.convertNode(fnNode)
				argExpr := c.convertApplyChainWithClassReplacement(argNode, lambdaNode, classNewExpr)
				f := c.factory
				args := f.NewNodeList([]*ast.Node{argExpr})
				args.Loc = c.rng(argNode)
				call := f.NewCallExpression(fnExpr, nil, nil, args, ast.NodeFlagsNone)
				call.Loc = c.rng(n)
				return call
			}
			if findLambdaInApplyChain(fnNode) != nil {
				// Lambda is in the function position — recurse function, convert arg normally.
				fnExpr := c.convertApplyChainWithClassReplacement(fnNode, lambdaNode, classNewExpr)
				argExpr := c.convertNode(argNode)
				f := c.factory
				args := f.NewNodeList([]*ast.Node{argExpr})
				args.Loc = c.rng(argNode)
				call := f.NewCallExpression(fnExpr, nil, nil, args, ast.NodeFlagsNone)
				call.Loc = c.rng(n)
				return call
			}
		}
	}
	// Fallback: just return the class expression (shouldn't happen if findLambdaInApplyChain succeeded).
	return classNewExpr
}

// convertClassFromLambda converts a nix lambda `self: let ... in { ... }` into a
// TypeScript class expression. The self parameter is rewritten to `this`.
//
// Input: function_expression node with structure:
//   identifier: self
//   let_expression (optional)
//     binding_set
//       binding: localVar = ...
//     attrset_expression
//       binding_set: { prop1 = ...; prop2 = ...; inherit ...; }
//
// Output (anonymous class expression): new class {
//   prop1 = ...;
//   prop2 = ...;
//   inheritedField = this.source.inheritedField;
// }()
func (c *converter) convertClassFromLambda(lambdaNode *sitter.Node, className ...string) *ast.Node {
	// Build class name identifier if provided.
	var classNameNode *ast.Node
	if len(className) > 0 && className[0] != "" {
		classNameNode = c.factory.NewIdentifier(className[0])
		// Use Loc at the lambda start so hover doesn't overlap members.
		pos := int(lambdaNode.StartByte())
		classNameNode.Loc = core.NewTextRange(pos, pos+len(className[0]))
	}
	f := c.factory

	// Find the self parameter name.
	paramNode := findChild(lambdaNode, "identifier")
	selfParam := "self"
	if paramNode != nil {
		selfParam = c.nodeText(paramNode)
	}

	// Set up class context for self→this rewriting.
	prevClassCtx := c.classContext
	c.classContext = &classTransformContext{selfParam: selfParam, letVars: make(map[string]string)}
	defer func() { c.classContext = prevClassCtx }()

	// Add self to scope (so it doesn't trigger `with` expression lookups).
	c.pushScope()
	c.addToScope(selfParam)
	defer c.popScope()

	// Find the body — either a let_expression or directly an attrset.
	bodyNode := findBodyChild(lambdaNode, paramNode)
	if bodyNode == nil {
		// Empty class
		members := f.NewNodeList(nil)
		members.Loc = c.rng(lambdaNode)
		cls := f.NewClassExpression(nil, classNameNode, nil, nil, members)
		cls.Loc = c.rng(lambdaNode)
		return cls
	}

	var members []*ast.Node
	var letBindingsNode *sitter.Node // binding_set from let
	var attrsetNode *sitter.Node     // the body attrset

	if bodyNode.Type() == "let_expression" {
		// Find the binding_set and the body of the let
		for i := 0; i < int(bodyNode.NamedChildCount()); i++ {
			child := bodyNode.NamedChild(i)
			if child.Type() == "binding_set" {
				letBindingsNode = child
			}
		}
		// Body of let is the last non-binding, non-comment child
		for i := int(bodyNode.NamedChildCount()) - 1; i >= 0; i-- {
			child := bodyNode.NamedChild(i)
			if child.Type() != "binding_set" && child.Type() != "binding" &&
				child.Type() != "inherit" && child.Type() != "inherit_from" &&
				child.Type() != "comment" {
				attrsetNode = child
				break
			}
		}
	} else if bodyNode.Type() == "attrset_expression" || bodyNode.Type() == "rec_attrset_expression" {
		attrsetNode = bodyNode
	} else {
		// Body is some other expression — wrap in a single return-value class.
		// This shouldn't normally happen for fixed-point callbacks.
		bodyExpr := c.convertNode(bodyNode)
		retProp := f.NewPropertyDeclaration(nil, f.NewIdentifier("value"), nil, nil, bodyExpr)
		retProp.Loc = c.rng(bodyNode)
		memberList := f.NewNodeList([]*ast.Node{retProp})
		memberList.Loc = c.rng(lambdaNode)
		cls := f.NewClassExpression(nil, classNameNode, nil, nil, memberList)
		cls.Loc = c.rng(lambdaNode)
		return cls
	}

	// Emit let bindings as private IIFE fields: #let0 = (() => { ...; return { vars }; })()
	if letBindingsNode != nil {
		letMembers := c.convertLetBindingsToClassFields(letBindingsNode)
		members = append(members, letMembers...)
	}

	// Emit attrset properties as class fields.
	if attrsetNode != nil {
		attrMembers := c.convertAttrsetToClassMembers(attrsetNode)
		members = append(members, attrMembers...)
	}

	memberList := f.NewNodeList(members)
	memberList.Loc = c.rng(lambdaNode)
	cls := f.NewClassExpression(nil, classNameNode, nil, nil, memberList)
	cls.Loc = c.rng(lambdaNode)
	return cls
}

// convertLetBindingsToClassFields converts let bindings into class property declarations.
// Each let binding becomes a class field. References to these fields from other class
// members are rewritten to `this.fieldName` via the classContext.letVars map.
func (c *converter) convertLetBindingsToClassFields(bindingSet *sitter.Node) []*ast.Node {
	f := c.factory
	var fields []*ast.Node

	c.walkBindings(bindingSet, func(child *sitter.Node) {
		switch child.Type() {
		case "binding":
			ab := c.parseBinding(child)
			if ab == nil {
				return
			}
			c.addToScope(ab.keyText)
			// Register in classContext so references get rewritten to this.#fieldName.
			if c.classContext != nil {
				c.classContext.letVars[ab.keyText] = ab.keyText
			}

			propName := f.NewPrivateIdentifier("#" + ab.keyText)
			propName.Loc = ab.keyNode.Loc

			var typeNode *ast.Node
			if ab.tsTypeNode != nil {
				typeNode = ab.tsTypeNode
			} else if ab.typeSig != nil {
				typeNode = c.nixSigToTypeNode(ab.typeSig, c.rng(ab.nixNode), ab.valueSitterNode)
			}

			field := f.NewPropertyDeclaration(nil, propName, nil, typeNode, ab.value)
			field.Loc = c.rng(ab.nixNode)
			fields = append(fields, field)

		case "inherit", "inherit_from":
			var props []*ast.Node
			if child.Type() == "inherit" {
				props = c.convertInherit(child)
			} else {
				props = c.convertInheritFrom(child)
			}
			for _, prop := range props {
				if prop.Kind == ast.KindPropertyAssignment {
					pa := prop.AsPropertyAssignment()
					name := pa.Name().AsIdentifier().Text
					c.addToScope(name)
					if c.classContext != nil {
						c.classContext.letVars[name] = name
					}
					nameId := f.NewPrivateIdentifier("#" + name)
					nameId.Loc = pa.Name().Loc
					field := f.NewPropertyDeclaration(nil, nameId, nil, nil, pa.Initializer)
					field.Loc = prop.Loc
					fields = append(fields, field)
				}
			}
		}
	})

	return fields
}

// convertAttrsetToClassMembers converts an attrset's bindings to class property declarations.
func (c *converter) convertAttrsetToClassMembers(attrsetNode *sitter.Node) []*ast.Node {
	f := c.factory
	var members []*ast.Node

	// Track emitted property names to skip duplicates (nix: last wins).
	emittedProps := make(map[string]bool)

	c.walkBindings(attrsetNode, func(child *sitter.Node) {
		switch child.Type() {
		case "binding":
			ab := c.parseBinding(child)
			if ab == nil {
				return
			}
			if emittedProps[ab.origKeyText] {
				return // skip duplicate
			}
			emittedProps[ab.origKeyText] = true

			propName := ab.keyNode
			if propName.Kind == ast.KindIdentifier {
				propName = f.NewIdentifier(ab.keyText)
				propName.Loc = ab.keyNode.Loc
			}

			var typeNode *ast.Node
			if ab.tsTypeNode != nil {
				typeNode = ab.tsTypeNode
			} else if ab.typeSig != nil {
				typeNode = c.nixSigToTypeNode(ab.typeSig, c.rng(ab.nixNode), ab.valueSitterNode)
			}

			// For properties that reference `this` (formerly `self`), emit as-is.
			// TypeScript class fields support `this` in initializers.
			prop := f.NewPropertyDeclaration(nil, propName, nil, typeNode, ab.value)
			prop.Loc = c.rng(ab.nixNode)
			members = append(members, prop)

		case "inherit":
			props := c.convertInherit(child)
			for _, prop := range props {
				if prop.Kind == ast.KindShorthandPropertyAssignment {
					name := prop.AsShorthandPropertyAssignment().Name().AsIdentifier().Text
					if emittedProps[name] {
						continue
					}
					emittedProps[name] = true
					nameId := f.NewIdentifier(name)
					nameId.Loc = prop.Loc
					// inherit x; → x = x; (the outer scope's x)
					outerRef := f.NewIdentifier(name)
					outerRef.Loc = prop.Loc
					pd := f.NewPropertyDeclaration(nil, nameId, nil, nil, outerRef)
					pd.Loc = prop.Loc
					members = append(members, pd)
				}
			}

		case "inherit_from":
			props := c.convertInheritFrom(child)
			for _, prop := range props {
				if prop.Kind == ast.KindPropertyAssignment {
					pa := prop.AsPropertyAssignment()
					name := pa.Name().AsIdentifier().Text
					if emittedProps[name] {
						continue
					}
					emittedProps[name] = true
					nameId := f.NewIdentifier(name)
					nameId.Loc = pa.Name().Loc
					pd := f.NewPropertyDeclaration(nil, nameId, nil, nil, pa.Initializer)
					pd.Loc = prop.Loc
					members = append(members, pd)
				}
			}
		}
	})

	return members
}

// convertNixImport handles bare `import <arg>` (the Nix keyword).
// Converts to `builtins.import(arg)`. The __import brand on .nix path
// expressions flows through the conditional type on builtins.import to
// provide the module's type.
func (c *converter) convertNixImport(n *sitter.Node, named []*sitter.Node) *ast.Node {
	f := c.factory
	argNode := named[1]

	builtinsId := f.NewIdentifier("builtins")
	builtinsId.Loc = c.rng(named[0])
	builtinsId.Flags |= ast.NodeFlagsReparsed
	importId := f.NewIdentifier("import")
	importId.Loc = c.rng(named[0])
	fn := f.NewPropertyAccessExpression(builtinsId, nil, importId, ast.NodeFlagsNone)
	fn.Loc = c.rng(named[0])

	arg := c.convertNode(argNode)
	if arg == nil {
		arg = c.at(f.NewIdentifier("undefined"), argNode)
	}

	argList := f.NewNodeList([]*ast.Node{arg})
	argList.Loc = c.rng(argNode)
	call := f.NewCallExpression(fn, nil, nil, argList, ast.NodeFlagsNone)
	call.Loc = c.rng(n)

	return call
}

// convertSelect converts `a.b` to PropertyAccessExpression.
func (c *converter) convertSelect(n *sitter.Node) *ast.Node {
	f := c.factory
	named := namedChildren(n)
	if len(named) < 2 {
		return c.at(f.NewIdentifier("undefined"), n)
	}

	obj := c.convertNode(named[0])
	attrNode := named[1]

	if attrNode.Type() == "attrpath" {
		parts := c.attrpathPartsForAccess(attrNode)
		if len(parts) == 0 {
			return obj
		}
		hasDefault := len(named) > 2
		result := obj
		for _, part := range parts {
			if part.Kind == ast.KindComputedPropertyName {
				// Cast to any to avoid TS7053 (element implicitly has 'any' type)
				// when the object doesn't have an index signature.
				anyType := f.NewKeywordTypeNode(ast.KindAnyKeyword)
				anyType.Loc = core.NewTextRange(result.Pos(), result.End())
				asAny := f.NewAsExpression(result, anyType)
				asAny.Loc = core.NewTextRange(result.Pos(), result.End())
				ea := f.NewElementAccessExpression(asAny, nil, part.AsComputedPropertyName().Expression, ast.NodeFlagsNone)
				ea.Loc = core.NewTextRange(result.Pos(), part.End())
				result = ea
			} else {
				// When there's a default value (nix `or`), cast to any and use
				// optional chaining to avoid TS2339 (property not found) and
				// TS2531 (possibly null/undefined).
				if hasDefault {
					anyType := f.NewKeywordTypeNode(ast.KindAnyKeyword)
					anyType.Loc = core.NewTextRange(result.Pos(), result.End())
					asAny := f.NewAsExpression(result, anyType)
					asAny.Loc = core.NewTextRange(result.Pos(), result.End())
					dotToken := f.NewToken(ast.KindDotToken)
					dotPos := part.Pos() - 1
					dotToken.Loc = core.NewTextRange(dotPos, part.Pos())
					pa := f.NewPropertyAccessExpression(asAny, dotToken, part, ast.NodeFlagsOptionalChain)
					pa.Loc = core.NewTextRange(result.Pos(), part.End())
					result = pa
				} else {
					dotToken := f.NewToken(ast.KindDotToken)
					dotPos := part.Pos() - 1
					dotToken.Loc = core.NewTextRange(dotPos, part.Pos())
					pa := f.NewPropertyAccessExpression(result, dotToken, part, ast.NodeFlagsNone)
					pa.Loc = core.NewTextRange(result.Pos(), part.End())
					result = pa
				}
			}
		}
		if hasDefault {
			defaultVal := c.convertNode(named[2])
			qqToken := f.NewToken(ast.KindQuestionQuestionToken)
			qqToken.Loc = c.rng(n)
			paren := f.NewParenthesizedExpression(f.NewBinaryExpression(nil, result, nil, qqToken, defaultVal))
			paren.Loc = c.rng(n)
			return paren
		}
		return result
	}

	attrName := c.nodeText(attrNode)
	nameId := f.NewIdentifier(sanitizePropertyName(attrName))
	nameId.Loc = c.rng(attrNode)
	dotToken := f.NewToken(ast.KindDotToken)
	dotPos := nameId.Pos() - 1
	dotToken.Loc = core.NewTextRange(dotPos, nameId.Pos())
	result := f.NewPropertyAccessExpression(obj, dotToken, nameId, ast.NodeFlagsNone)
	result.Loc = c.rng(n)

	if len(named) > 2 {
		defaultVal := c.convertNode(named[2])
		qqToken := f.NewToken(ast.KindQuestionQuestionToken)
		qqToken.Loc = c.rng(n)
		paren := f.NewParenthesizedExpression(f.NewBinaryExpression(nil, result, nil, qqToken, defaultVal))
			paren.Loc = c.rng(n)
			return paren
	}
	return result
}

// convertBinary converts Nix binary expressions to TS equivalents.
func (c *converter) convertBinary(n *sitter.Node) *ast.Node {
	f := c.factory
	named := namedChildren(n)
	if len(named) < 2 {
		return c.at(f.NewIdentifier("undefined"), n)
	}
	left := c.convertNode(named[0])
	right := c.convertNode(named[1])

	op := ""
	for i := 0; i < int(n.ChildCount()); i++ {
		child := n.Child(i)
		if !child.IsNamed() || child.Type() == "comment" {
			text := c.nodeText(child)
			switch text {
			case "+", "-", "*", "/", "<", ">", "<=", ">=", "==", "!=",
				"&&", "||", "->", "//", "++":
				op = text
			}
		}
	}

	mkOp := func(kind ast.Kind) *ast.Node {
		t := f.NewToken(kind)
		t.Loc = c.rng(n)
		return t
	}

	switch op {
	case "+":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindPlusToken), right)
	case "-":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindMinusToken), right)
	case "*":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindAsteriskToken), right)
	case "/":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindSlashToken), right)
	case "<":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindLessThanToken), right)
	case ">":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindGreaterThanToken), right)
	case "<=":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindLessThanEqualsToken), right)
	case ">=":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindGreaterThanEqualsToken), right)
	case "==":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindEqualsEqualsEqualsToken), right)
	case "!=":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindExclamationEqualsEqualsToken), right)
	case "&&":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindAmpersandAmpersandToken), right)
	case "||":
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindBarBarToken), right)
	case "->":
		notA := f.NewPrefixUnaryExpression(ast.KindExclamationToken, left)
		notA.Loc = c.rng(named[0])
		return f.NewBinaryExpression(nil, notA, nil, mkOp(ast.KindBarBarToken), right)
	case "//":
		sl := f.NewSpreadAssignment(left)
		sl.Loc = c.rng(named[0])
		sr := f.NewSpreadAssignment(right)
		sr.Loc = c.rng(named[1])
		list := f.NewNodeList([]*ast.Node{sl, sr})
		list.Loc = c.rng(n)
		return f.NewObjectLiteralExpression(list, false)
	case "++":
		sl := f.NewSpreadElement(left)
		sl.Loc = c.rng(named[0])
		sr := f.NewSpreadElement(right)
		sr.Loc = c.rng(named[1])
		list := f.NewNodeList([]*ast.Node{sl, sr})
		list.Loc = c.rng(n)
		return f.NewArrayLiteralExpression(list, false)
	default:
		return f.NewBinaryExpression(nil, left, nil, mkOp(ast.KindPlusToken), right)
	}
}

// convertUnary handles !expr and -expr.
func (c *converter) convertUnary(n *sitter.Node) *ast.Node {
	f := c.factory
	named := namedChildren(n)
	if len(named) < 1 {
		return c.at(f.NewIdentifier("undefined"), n)
	}
	operand := c.convertNode(named[0])

	op := ""
	for i := 0; i < int(n.ChildCount()); i++ {
		child := n.Child(i)
		if !child.IsNamed() {
			text := c.nodeText(child)
			if text == "!" || text == "-" {
				op = text
			}
		}
	}

	switch op {
	case "!":
		return f.NewPrefixUnaryExpression(ast.KindExclamationToken, operand)
	case "-":
		return f.NewPrefixUnaryExpression(ast.KindMinusToken, operand)
	default:
		return operand
	}
}

// convertString handles "string" and ''indented string''.
func (c *converter) convertString(n *sitter.Node) *ast.Node {
	f := c.factory

	hasInterp := false
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if n.NamedChild(i).Type() == "interpolation" {
			hasInterp = true
			break
		}
	}

	if !hasInterp {
		text := c.nodeText(n)
		if strings.HasPrefix(text, "\"") {
			text = strings.Trim(text, "\"")
		} else if strings.HasPrefix(text, "''") {
			text = strings.TrimPrefix(text, "''")
			text = strings.TrimSuffix(text, "''")
		}
		return f.NewStringLiteral(text, ast.TokenFlagsNone)
	}

	// Template string with interpolations.
	// Track interpolation nodes and the text segments between them so we can
	// assign accurate Loc ranges to TemplateHead/Middle/Tail/Span nodes.
	type interpInfo struct {
		expr *ast.Node      // converted expression inside ${...}
		node *sitter.Node   // the interpolation tree-sitter node
	}
	var interps []interpInfo
	strStart := int(n.StartByte())
	strEnd := int(n.EndByte())

	for i := 0; i < int(n.ChildCount()); i++ {
		child := n.Child(i)
		if child.Type() == "interpolation" {
			var expr *ast.Node
			if child.NamedChildCount() > 0 {
				expr = c.convertNode(child.NamedChild(0))
			} else {
				expr = f.NewIdentifier("undefined")
				expr.Loc = c.rng(child)
			}
			interps = append(interps, interpInfo{expr: expr, node: child})
		}
	}

	if len(interps) == 0 {
		text := c.nodeText(n)
		if strings.HasPrefix(text, "\"") {
			text = strings.Trim(text, "\"")
		} else if strings.HasPrefix(text, "''") {
			text = strings.TrimPrefix(text, "''")
			text = strings.TrimSuffix(text, "''")
		}
		return f.NewStringLiteral(text, ast.TokenFlagsNone)
	}

	// Head: from string start to first interpolation start
	firstInterpStart := int(interps[0].node.StartByte())
	headText := string(c.source[strStart:firstInterpStart])
	headNode := f.NewTemplateHead(headText, headText, ast.TokenFlagsNone)
	headNode.Loc = core.NewTextRange(strStart, firstInterpStart)

	var templateSpans []*ast.Node
	for i, interp := range interps {
		interpEnd := int(interp.node.EndByte())
		var nextStart int
		if i+1 < len(interps) {
			nextStart = int(interps[i+1].node.StartByte())
		} else {
			nextStart = strEnd
		}

		midText := string(c.source[interpEnd:nextStart])
		var literal *ast.Node
		if i+1 < len(interps) {
			literal = f.NewTemplateMiddle(midText, midText, ast.TokenFlagsNone)
		} else {
			literal = f.NewTemplateTail(midText, midText, ast.TokenFlagsNone)
		}
		literal.Loc = core.NewTextRange(interpEnd, nextStart)

		ts := f.NewTemplateSpan(interp.expr, literal)
		ts.Loc = core.NewTextRange(firstInterpStart, nextStart)
		templateSpans = append(templateSpans, ts)
	}

	spanList := f.NewNodeList(templateSpans)
	spanList.Loc = core.NewTextRange(firstInterpStart, strEnd)
	tmpl := f.NewTemplateExpression(headNode, spanList)
	tmpl.Loc = core.NewTextRange(strStart, strEnd)
	return tmpl
}

// convertList converts [a b c] to [a, b, c].
func (c *converter) convertList(n *sitter.Node) *ast.Node {
	f := c.factory
	var elements []*ast.Node
	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		if child.Type() == "comment" {
			continue
		}
		elem := c.convertNode(child)
		if elem == nil {
			elem = c.at(f.NewIdentifier("undefined"), child)
		}
		elements = append(elements, elem)
	}
	list := f.NewNodeList(elements)
	list.Loc = c.rng(n)
	return f.NewArrayLiteralExpression(list, len(elements) > 3)
}

// convertWith: for v0, just emit the body.
func (c *converter) convertWith(n *sitter.Node) *ast.Node {
	named := namedChildren(n)
	if len(named) < 2 {
		return c.at(c.factory.NewIdentifier("undefined"), n)
	}
	// Convert the `with` expression (e.g. `pkgs` in `with pkgs; body`)
	withExpr := c.convertNode(named[0])
	c.pushWith(withExpr)
	body := c.convertNode(named[1])
	c.popWith()
	return body
}

// convertAssert: just emit the body.
func (c *converter) convertAssert(n *sitter.Node) *ast.Node {
	named := namedChildren(n)
	if len(named) < 2 {
		return c.at(c.factory.NewIdentifier("undefined"), n)
	}
	return c.convertNode(named[1])
}

// convertHasAttr converts `expr ? attrpath` to `"attr" in expr`.
func (c *converter) convertHasAttr(n *sitter.Node) *ast.Node {
	f := c.factory
	named := namedChildren(n)
	if len(named) < 2 {
		return c.at(f.NewIdentifier("undefined"), n)
	}

	expr := c.convertNode(named[0])
	attrNode := named[1]
	attrName := c.nodeText(attrNode)
	if attrNode.Type() == "attrpath" && attrNode.NamedChildCount() > 0 {
		attrName = c.nodeText(attrNode.NamedChild(0))
	}

	strLit := f.NewStringLiteral(attrName, ast.TokenFlagsNone)
	strLit.Loc = c.rng(attrNode)
	inToken := f.NewToken(ast.KindInKeyword)
	inToken.Loc = c.rng(n)

	return f.NewBinaryExpression(nil, strLit, nil, inToken, expr)
}

// walkBindings iterates over bindings, descending into binding_set nodes.
func (c *converter) walkBindings(n *sitter.Node, fn func(*sitter.Node)) {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		switch child.Type() {
		case "binding_set":
			for j := 0; j < int(child.NamedChildCount()); j++ {
				fn(child.NamedChild(j))
			}
		case "binding", "inherit", "inherit_from":
			fn(child)
		}
	}
}

// Helper functions

func findChild(n *sitter.Node, typ string) *sitter.Node {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		if child.Type() == typ {
			return child
		}
	}
	return nil
}

func findBodyChild(n *sitter.Node, exclude ...*sitter.Node) *sitter.Node {
	excludeSet := make(map[*sitter.Node]bool)
	for _, e := range exclude {
		if e != nil {
			excludeSet[e] = true
		}
	}
	for i := int(n.NamedChildCount()) - 1; i >= 0; i-- {
		child := n.NamedChild(i)
		if child.Type() == "comment" || excludeSet[child] {
			continue
		}
		if child.Type() == "formals" || child.Type() == "identifier" {
			continue
		}
		return child
	}
	return nil
}

func namedChildren(n *sitter.Node) []*sitter.Node {
	var children []*sitter.Node
	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		if child.Type() != "comment" {
			children = append(children, child)
		}
	}
	return children
}

// filterNilNodes removes nil entries from a node list.
func filterNilNodes(nodes []*ast.Node, f *ast.NodeFactory) []*ast.Node {
	result := make([]*ast.Node, 0, len(nodes))
	for _, n := range nodes {
		if n != nil {
			result = append(result, n)
		}
	}
	return result
}

// shiftNodePositions shifts all Loc ranges in the AST by the given offset.
// Used to map TS-parsed node positions into the nix source coordinate space.
func shiftNodePositions(node *ast.Node, offset int) {
	if node == nil {
		return
	}
	node.Loc = core.NewTextRange(node.Pos()+offset, node.End()+offset)
	node.ForEachChild(func(child *ast.Node) bool {
		shiftNodePositions(child, offset)
		return false
	})
}

// setParents sets parent pointers on all nodes. Any node with invalid Loc
// gets (0,0) to prevent scanner panics.
func setParents(node *ast.Node, parent *ast.Node) {
	if node == nil {
		return
	}
	node.Parent = parent
	if node.Loc.Pos() < 0 || node.Loc.End() < 0 {
		node.Loc = core.NewTextRange(0, 0)
	}
	node.ForEachChild(func(child *ast.Node) bool {
		setParents(child, node)
		return false
	})
}

// sanitizePropertyName handles characters invalid in JS identifiers (hyphens, quotes)
// but does NOT rename keywords — they're valid as property access names (obj.import).
func sanitizePropertyName(name string) string {
	name = strings.ReplaceAll(name, "-", "_")
	name = strings.ReplaceAll(name, "'", "_")
	return name
}

// tsReservedWords are identifiers that cannot be used as variable names in TS/JS strict mode.
// Modules are automatically strict mode, so these all apply.
var tsReservedWords = map[string]bool{
	// Keywords
	"break": true, "case": true, "catch": true, "class": true, "const": true,
	"continue": true, "debugger": true, "default": true, "delete": true, "do": true,
	"else": true, "enum": true, "export": true, "extends": true, "false": true,
	"finally": true, "for": true, "function": true, "if": true, "import": true,
	"in": true, "instanceof": true, "new": true, "null": true, "return": true,
	"super": true, "switch": true, "this": true, "throw": true, "true": true,
	"try": true, "typeof": true, "var": true, "void": true, "while": true,
	"with": true, "yield": true,
	// Strict mode reserved
	"let": true, "static": true, "implements": true, "interface": true,
	"package": true, "private": true, "protected": true, "public": true,
	// Not technically reserved but cause issues
	"eval": true, "arguments": true,
}

func sanitizeIdentifier(name string) string {
	name = strings.ReplaceAll(name, "-", "_")
	name = strings.ReplaceAll(name, "'", "_")
	// Reserved word sanitization removed — we suppress TS1214/TS1215 for .nix
	// files in the binder (checkContextualIdentifier).
	return name
}
