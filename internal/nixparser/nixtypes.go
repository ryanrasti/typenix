package nixparser

import (
	"fmt"
	"regexp"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/core"
)

// NixTypeSignature represents a parsed Haskell-style type annotation
// from a Nix doc comment. e.g. "join :: String -> [String] -> String"
type NixTypeSignature struct {
	Name    string
	NixType NixType
}

// NixType is a parsed type from a Nix type annotation.
type NixType interface {
	nixType()
	// ToTS converts the type to a TypeScript type string.
	ToTS(vars map[string]bool) string
}

// NixSimpleType is a named type like String, Bool, Int, Any, AttrSet, etc.
type NixSimpleType struct{ Name string }

func (NixSimpleType) nixType() {}
func (t NixSimpleType) ToTS(vars map[string]bool) string {
	switch t.Name {
	case "String", "Path":
		return "string"
	case "Bool", "bool":
		return "boolean"
	case "Int", "Float", "Number":
		return "number"
	case "Any":
		return "any"
	case "Null":
		return "null"
	case "AttrSet":
		return "Record<string, any>"
	case "Derivation":
		return "Derivation"
	default:
		return t.Name
	}
}

// NixTypeVar is a type variable like a, b, c.
type NixTypeVar struct{ Name string }

func (NixTypeVar) nixType() {}
func (t NixTypeVar) ToTS(vars map[string]bool) string {
	return strings.ToUpper(t.Name)
}

// NixListType is [a] or [String].
type NixListType struct{ Elem NixType }

func (NixListType) nixType() {}
func (t NixListType) ToTS(vars map[string]bool) string {
	inner := t.Elem.ToTS(vars)
	// Wrap function types and unions in parens for array
	if _, ok := t.Elem.(*NixFuncType); ok {
		return "(" + inner + ")[]"
	}
	if _, ok := t.Elem.(*NixUnionType); ok {
		return "(" + inner + ")[]"
	}
	return inner + "[]"
}

// NixFuncType is a -> b (curried function).
type NixFuncType struct {
	Arg    NixType
	Return NixType
}

func (NixFuncType) nixType() {}
func (t NixFuncType) ToTS(vars map[string]bool) string {
	// Flatten the curried chain and use fresh param names.
	paramNames := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	var params []NixType
	ret := NixType(&t)
	for {
		if ft, ok := ret.(*NixFuncType); ok {
			params = append(params, ft.Arg)
			ret = ft.Return
		} else {
			break
		}
	}
	result := ret.ToTS(vars)
	for i := len(params) - 1; i >= 0; i-- {
		pname := "x"
		if i < len(paramNames) {
			pname = paramNames[i]
		}
		result = "(" + pname + ": " + params[i].ToTS(vars) + ") => " + result
	}
	return result
}

// NixUnionType is (a | b).
type NixUnionType struct{ Alts []NixType }

func (NixUnionType) nixType() {}
func (t NixUnionType) ToTS(vars map[string]bool) string {
	parts := make([]string, len(t.Alts))
	for i, alt := range t.Alts {
		parts[i] = alt.ToTS(vars)
	}
	return strings.Join(parts, " | ")
}

// NixRecordType is { name :: Type; ... } or { [String] :: a } (indexed).
type NixRecordType struct {
	Fields  []NixRecordField
	Indexed *NixIndexedRecord // non-nil if { [String] :: a }
}

type NixRecordField struct {
	Name     string
	Type     NixType
	Optional bool
}

type NixIndexedRecord struct {
	KeyType   NixType
	ValueType NixType
}

func (NixRecordType) nixType() {}
func (t NixRecordType) ToTS(vars map[string]bool) string {
	if t.Indexed != nil {
		return "Record<" + t.Indexed.KeyType.ToTS(vars) + ", " + t.Indexed.ValueType.ToTS(vars) + ">"
	}
	parts := make([]string, len(t.Fields))
	for i, f := range t.Fields {
		opt := ""
		if f.Optional {
			opt = "?"
		}
		parts[i] = f.Name + opt + ": " + f.Type.ToTS(vars)
	}
	return "{ " + strings.Join(parts, "; ") + " }"
}

// ParseNixTypeSignature parses a line like "name :: Type -> Type -> Type".
// Returns nil if the line doesn't contain a valid signature.
func ParseNixTypeSignature(line string) *NixTypeSignature {
	line = strings.TrimSpace(line)
	idx := strings.Index(line, "::")
	if idx < 0 {
		return nil
	}
	name := strings.TrimSpace(line[:idx])
	if name == "" || strings.ContainsAny(name, " \t({[") {
		return nil
	}
	rest := strings.TrimSpace(line[idx+2:])
	if rest == "" {
		return nil
	}
	// Skip type signatures that contain nix value syntax (= assignment)
	// e.g., { success = true; ... } — these are not pure type annotations.
	if strings.Contains(rest, " = ") {
		return nil
	}

	p := &typeParser{input: rest, pos: 0}
	typ := p.parseType()
	if typ == nil {
		return nil
	}

	return &NixTypeSignature{Name: name, NixType: typ}
}

// ToTypeScript converts the signature to a TypeScript function type string.
// Multi-arg functions are curried: a -> b -> c becomes (a: A) => (b: B) => C
func (sig *NixTypeSignature) ToTypeScript() string {
	// Collect all type variables.
	vars := make(map[string]bool)
	collectVars(sig.NixType, vars)

	// Build generic prefix if there are type variables.
	var genericPrefix string
	if len(vars) > 0 {
		sorted := sortedKeys(vars)
		parts := make([]string, len(sorted))
		for i, v := range sorted {
			parts[i] = strings.ToUpper(v)
		}
		genericPrefix = "<" + strings.Join(parts, ", ") + ">"
	}

	// Flatten curried functions into params.
	var params []NixType
	ret := sig.NixType
	for {
		if ft, ok := ret.(*NixFuncType); ok {
			params = append(params, ft.Arg)
			ret = ft.Return
		} else {
			break
		}
	}

	if len(params) == 0 {
		// Not a function, just a type.
		return genericPrefix + ret.ToTS(vars)
	}

	// Build curried: (a: T) => (b: T) => ... => RetT
	paramNames := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	result := ret.ToTS(vars)
	for i := len(params) - 1; i >= 0; i-- {
		pname := "x"
		if i < len(paramNames) {
			pname = paramNames[i]
		}
		result = "(" + pname + ": " + params[i].ToTS(vars) + ") => " + result
	}

	return genericPrefix + result
}

func collectVars(t NixType, vars map[string]bool) {
	switch v := t.(type) {
	case *NixTypeVar:
		vars[v.Name] = true
	case *NixListType:
		collectVars(v.Elem, vars)
	case *NixFuncType:
		collectVars(v.Arg, vars)
		collectVars(v.Return, vars)
	case *NixUnionType:
		for _, alt := range v.Alts {
			collectVars(alt, vars)
		}
	case *NixRecordType:
		for _, f := range v.Fields {
			collectVars(f.Type, vars)
		}
		if v.Indexed != nil {
			collectVars(v.Indexed.KeyType, vars)
			collectVars(v.Indexed.ValueType, vars)
		}
	}
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// Simple alphabetical sort.
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}

// --- Type parser ---

type typeParser struct {
	input string
	pos   int
}

func (p *typeParser) peek() byte {
	p.skipSpaces()
	if p.pos >= len(p.input) {
		return 0
	}
	return p.input[p.pos]
}

func (p *typeParser) skipSpaces() {
	for p.pos < len(p.input) && (p.input[p.pos] == ' ' || p.input[p.pos] == '\t') {
		p.pos++
	}
}

func (p *typeParser) parseType() NixType {
	left := p.parseAtom()
	if left == nil {
		return nil
	}

	// Check for -> (function type)
	p.skipSpaces()
	if p.pos+1 < len(p.input) && p.input[p.pos] == '-' && p.input[p.pos+1] == '>' {
		p.pos += 2
		right := p.parseType()
		if right == nil {
			return left
		}
		return &NixFuncType{Arg: left, Return: right}
	}

	// Check for | (union type)
	p.skipSpaces()
	if p.pos < len(p.input) && p.input[p.pos] == '|' {
		alts := []NixType{left}
		for p.pos < len(p.input) && p.input[p.pos] == '|' {
			p.pos++ // skip '|'
			alt := p.parseType()
			if alt != nil {
				alts = append(alts, alt)
			}
		}
		if len(alts) == 1 {
			return alts[0]
		}
		return &NixUnionType{Alts: alts}
	}

	return left
}

func (p *typeParser) parseAtom() NixType {
	p.skipSpaces()
	if p.pos >= len(p.input) {
		return nil
	}

	ch := p.input[p.pos]

	switch {
	case ch == '[':
		return p.parseList()
	case ch == '(':
		return p.parseParen()
	case ch == '{':
		return p.parseRecord()
	default:
		return p.parseNameOrVar()
	}
}

func (p *typeParser) parseList() NixType {
	p.pos++ // skip '['
	elem := p.parseType()
	if elem == nil {
		elem = &NixSimpleType{Name: "Any"}
	}
	p.skipSpaces()
	if p.pos < len(p.input) && p.input[p.pos] == ']' {
		p.pos++
	}
	return &NixListType{Elem: elem}
}

func (p *typeParser) parseParen() NixType {
	p.pos++ // skip '('
	inner := p.parseType()
	if inner == nil {
		p.skipSpaces()
		if p.pos < len(p.input) && p.input[p.pos] == ')' {
			p.pos++
		}
		return &NixSimpleType{Name: "Any"}
	}

	// Check for named parameter: (name :: Type) — use the Type, ignore the name.
	p.skipSpaces()
	if p.pos+1 < len(p.input) && p.input[p.pos] == ':' && p.input[p.pos+1] == ':' {
		p.pos += 2 // skip '::'
		inner = p.parseType()
		if inner == nil {
			inner = &NixSimpleType{Name: "Any"}
		}
		p.skipSpaces()
		if p.pos < len(p.input) && p.input[p.pos] == ')' {
			p.pos++
		}
		return inner
	}

	// Check for union: (a | b | c)
	p.skipSpaces()
	if p.pos < len(p.input) && p.input[p.pos] == '|' {
		alts := []NixType{inner}
		for p.pos < len(p.input) && p.input[p.pos] == '|' {
			p.pos++ // skip '|'
			alt := p.parseType()
			if alt != nil {
				alts = append(alts, alt)
			}
		}
		p.skipSpaces()
		if p.pos < len(p.input) && p.input[p.pos] == ')' {
			p.pos++
		}
		if len(alts) == 1 {
			return alts[0]
		}
		return &NixUnionType{Alts: alts}
	}

	p.skipSpaces()
	if p.pos < len(p.input) && p.input[p.pos] == ')' {
		p.pos++
	}
	return inner
}

func (p *typeParser) parseRecord() NixType {
	p.pos++ // skip '{'
	p.skipSpaces()

	// Check for indexed record: { [String] :: a }
	if p.pos < len(p.input) && p.input[p.pos] == '[' {
		p.pos++ // skip '['
		keyType := p.parseNameOrVar()
		p.skipSpaces()
		if p.pos < len(p.input) && p.input[p.pos] == ']' {
			p.pos++
		}
		p.skipSpaces()
		// Expect ::
		if p.pos+1 < len(p.input) && p.input[p.pos] == ':' && p.input[p.pos+1] == ':' {
			p.pos += 2
		}
		valType := p.parseType()
		p.skipSpaces()
		// Skip optional ;
		if p.pos < len(p.input) && p.input[p.pos] == ';' {
			p.pos++
		}
		p.skipSpaces()
		if p.pos < len(p.input) && p.input[p.pos] == '}' {
			p.pos++
		}
		return &NixRecordType{
			Indexed: &NixIndexedRecord{KeyType: keyType, ValueType: valType},
		}
	}

	// Named fields: { name :: Type; name2 :: Type2; }
	var fields []NixRecordField
	for p.pos < len(p.input) && p.input[p.pos] != '}' {
		p.skipSpaces()
		if p.pos >= len(p.input) || p.input[p.pos] == '}' {
			break
		}

		// Read field name
		start := p.pos
		for p.pos < len(p.input) && p.input[p.pos] != ':' && p.input[p.pos] != ' ' && p.input[p.pos] != '}' {
			p.pos++
		}
		fieldName := strings.TrimSpace(p.input[start:p.pos])
		if fieldName == "" {
			// Nothing here parses as a field (e.g. a TypeScript-style `name: T`
			// leaves us at its single ':'). Every branch below tolerates missing
			// tokens without advancing, so continuing would spin forever at
			// this position; give up on the record instead.
			break
		}

		// Check for optional marker '?'
		optional := false
		p.skipSpaces()
		if p.pos < len(p.input) && p.input[p.pos] == '?' {
			optional = true
			p.pos++
		}

		p.skipSpaces()
		// Expect ::
		if p.pos+1 < len(p.input) && p.input[p.pos] == ':' && p.input[p.pos+1] == ':' {
			p.pos += 2
		}

		fieldType := p.parseType()
		if fieldType == nil {
			fieldType = &NixSimpleType{Name: "Any"}
		}

		// Check for Nix-style optional: `name :: Type ? default`
		p.skipSpaces()
		if p.pos < len(p.input) && p.input[p.pos] == '?' {
			optional = true
			p.pos++ // skip '?'
			// Skip the default value (everything until ';' or '}')
			for p.pos < len(p.input) && p.input[p.pos] != ';' && p.input[p.pos] != '}' {
				p.pos++
			}
		}

		fields = append(fields, NixRecordField{Name: fieldName, Type: fieldType, Optional: optional})

		p.skipSpaces()
		if p.pos < len(p.input) && p.input[p.pos] == ';' {
			p.pos++
		}
	}

	if p.pos < len(p.input) && p.input[p.pos] == '}' {
		p.pos++
	}

	return &NixRecordType{Fields: fields}
}

func (p *typeParser) parseNameOrVar() NixType {
	p.skipSpaces()
	start := p.pos
	for p.pos < len(p.input) {
		ch := p.input[p.pos]
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '\'' || ch == '_' {
			p.pos++
		} else {
			break
		}
	}
	name := p.input[start:p.pos]
	if name == "" {
		return nil
	}

	// Single lowercase letter (or common type var patterns) = type variable
	if isTypeVar(name) {
		return &NixTypeVar{Name: name}
	}

	return &NixSimpleType{Name: name}
}

func isTypeVar(name string) bool {
	if len(name) == 1 && name[0] >= 'a' && name[0] <= 'z' {
		return true
	}
	// Common multi-char type vars in Nix docs
	switch name {
	case "bool": // sometimes lowercase bool is used as a type
		return false
	}
	return false
}

// --- Doc comment extraction ---

var typeBlockRe = regexp.MustCompile("(?s)#\\s*Type\\s*\n\\s*```\\s*\n\\s*(.+?)\\s*\n\\s*```")

// ExtractDocTypeSignatures finds all `# Type` blocks in a nix source file
// and parses the Haskell-style type signatures within them.
func ExtractDocTypeSignatures(source string) []*NixTypeSignature {
	matches := typeBlockRe.FindAllStringSubmatch(source, -1)
	var sigs []*NixTypeSignature
	for _, m := range matches {
		block := strings.TrimSpace(m[1])
		lines := strings.Split(block, "\n")

		// Only parse single-line type signatures (name :: Type).
		// Multi-line signatures with attrset types are too complex and
		// reference nix-specific type names that don't exist in TS.
		// Skip blocks that span multiple lines (excluding empty lines).
		nonEmptyLines := 0
		for _, l := range lines {
			if strings.TrimSpace(l) != "" {
				nonEmptyLines++
			}
		}
		if nonEmptyLines > 1 {
			continue
		}

		for _, l := range lines {
			l = strings.TrimSpace(l)
			if sig := ParseNixTypeSignature(l); sig != nil {
				sigs = append(sigs, sig)
			}
		}
	}
	return sigs
}


// NixTypeSignatureToDeclaration generates a TypeScript declaration string
// like "declare function join(a: string): (b: string[]) => string;"
func (sig *NixTypeSignature) ToDeclaration() string {
	ts := sig.ToTypeScript()
	return fmt.Sprintf("  %s: %s;", sig.Name, ts)
}

// --- AST node generation ---

// nixTypeToAST converts a parsed NixType to a tsgo AST TypeNode.
func (c *converter) nixTypeToAST(t NixType, loc core.TextRange) *ast.Node {
	f := c.factory
	switch v := t.(type) {
	case *NixSimpleType:
		switch v.Name {
		case "String", "Path":
			n := f.NewKeywordTypeNode(ast.KindStringKeyword)
			n.Loc = loc
			return n
		case "Bool", "bool":
			n := f.NewKeywordTypeNode(ast.KindBooleanKeyword)
			n.Loc = loc
			return n
		case "Int", "Float", "Number":
			n := f.NewKeywordTypeNode(ast.KindNumberKeyword)
			n.Loc = loc
			return n
		case "Any":
			n := f.NewKeywordTypeNode(ast.KindAnyKeyword)
			n.Loc = loc
			return n
		case "Null":
			n := f.NewKeywordTypeNode(ast.KindNullKeyword)
			n.Loc = loc
			return n
		default:
			// Only emit type references for known TypeScript types.
			// Unknown nix-specific types (GVariant, FileSet, etc.) become 'any'.
			knownTypes := map[string]bool{
				"Derivation": true, "DerivationArgs": true,
				"Array": true, "Record": true, "Partial": true,
				"NixValue": true, "Path": true, "Builtins": true,
				"FileSet": true,
			}
			safeName := sanitizeIdentifier(v.Name)
			if knownTypes[safeName] {
				id := f.NewIdentifier(safeName)
				id.Loc = loc
				ref := f.NewTypeReferenceNode(id, nil)
				ref.Loc = loc
				return ref
			}
			// Unknown type — use 'any'.
			n := f.NewKeywordTypeNode(ast.KindAnyKeyword)
			n.Loc = loc
			return n
		}

	case *NixTypeVar:
		// Type variables (a, b, etc.) in nix type signatures become 'any'
		// since we don't have a generic type context to bind them.
		n := f.NewKeywordTypeNode(ast.KindAnyKeyword)
		n.Loc = loc
		return n

	case *NixListType:
		elem := c.nixTypeToAST(v.Elem, loc)
		arr := f.NewArrayTypeNode(elem)
		arr.Loc = loc
		return arr

	case *NixFuncType:
		return c.nixFuncTypeToAST(v, nil, loc)

	case *NixUnionType:
		var types []*ast.Node
		for _, alt := range v.Alts {
			types = append(types, c.nixTypeToAST(alt, loc))
		}
		typeList := f.NewNodeList(types)
		typeList.Loc = loc
		u := f.NewUnionTypeNode(typeList)
		u.Loc = loc
		return u

	case *NixRecordType:
		if v.Indexed != nil {
			// Record<K, V> — use TypeReference
			id := f.NewIdentifier("Record")
			id.Loc = loc
			kType := c.nixTypeToAST(v.Indexed.KeyType, loc)
			vType := c.nixTypeToAST(v.Indexed.ValueType, loc)
			args := f.NewNodeList([]*ast.Node{kType, vType})
			args.Loc = loc
			ref := f.NewTypeReferenceNode(id, args)
			ref.Loc = loc
			return ref
		}
		// Named fields: { name: Type; ... }
		var members []*ast.Node
		for _, field := range v.Fields {
			nameId := f.NewIdentifier(field.Name)
			nameId.Loc = loc
			fieldType := c.nixTypeToAST(field.Type, loc)
			var questionToken *ast.Node
			if field.Optional {
				questionToken = f.NewToken(ast.KindQuestionToken)
				questionToken.Loc = loc
			}
			prop := f.NewPropertySignatureDeclaration(nil, nameId, questionToken, fieldType, nil)
			prop.Loc = loc
			members = append(members, prop)
		}
		memberList := f.NewNodeList(members)
		memberList.Loc = loc
		tl := f.NewTypeLiteralNode(memberList)
		tl.Loc = loc
		return tl

	default:
		n := f.NewKeywordTypeNode(ast.KindAnyKeyword)
		n.Loc = loc
		return n
	}
}

// nixFuncTypeToAST converts a curried function type to an AST FunctionTypeNode.
// If typeParams is nil, it collects type variables and adds generic params.
func (c *converter) nixFuncTypeToAST(ft *NixFuncType, typeParams *ast.NodeList, loc core.TextRange) *ast.Node {
	return c.nixFuncTypeToASTWithNames(ft, typeParams, loc, nil)
}

func (c *converter) nixFuncTypeToASTWithNames(ft *NixFuncType, typeParams *ast.NodeList, loc core.TextRange, realParamNames []string) *ast.Node {
	f := c.factory

	// Flatten the curried chain.
	var paramTypes []NixType
	ret := NixType(ft)
	for {
		if fn, ok := ret.(*NixFuncType); ok {
			paramTypes = append(paramTypes, fn.Arg)
			ret = fn.Return
		} else {
			break
		}
	}

	// Collect type variables for generic params (only at top level).
	if typeParams == nil {
		vars := make(map[string]bool)
		collectVars(ft, vars)
		if len(vars) > 0 {
			sorted := sortedKeys(vars)
			var tps []*ast.Node
			for _, v := range sorted {
				nameId := f.NewIdentifier(strings.ToUpper(v))
				nameId.Loc = loc
				tp := f.NewTypeParameterDeclaration(nil, nameId, nil, nil)
				tp.Loc = loc
				tps = append(tps, tp)
			}
			typeParams = f.NewNodeList(tps)
			typeParams.Loc = loc
		}
	}

	// Build the curried function type from inside out.
	retType := c.nixTypeToAST(ret, loc)

	for i := len(paramTypes) - 1; i >= 0; i-- {
		pname := fmt.Sprintf("arg%d", i+1)
		if i < len(realParamNames) && realParamNames[i] != "" {
			pname = realParamNames[i]
		}
		pId := f.NewIdentifier(pname)
		pId.Loc = loc
		pType := c.nixTypeToAST(paramTypes[i], loc)
		param := f.NewParameterDeclaration(nil, nil, pId, nil, pType, nil)
		param.Loc = loc
		paramList := f.NewNodeList([]*ast.Node{param})
		paramList.Loc = loc

		// Only the outermost function gets the type params.
		var tp *ast.NodeList
		if i == 0 {
			tp = typeParams
		}
		fnType := f.NewFunctionTypeNode(tp, paramList, retType)
		fnType.Loc = loc
		retType = fnType
	}

	return retType
}

// nixSigToTypeNode converts a full NixTypeSignature to an AST TypeNode
// suitable for use as a type annotation on a variable declaration.
// If valueSitterNode is non-nil and is a lambda chain, parameter names
// are extracted from the actual function definition instead of using
// generic names like a, b, c.
func (c *converter) nixSigToTypeNode(sig *NixTypeSignature, loc core.TextRange, valueSitterNode ...*sitter.Node) *ast.Node {
	if ft, ok := sig.NixType.(*NixFuncType); ok {
		var paramNames []string
		if len(valueSitterNode) > 0 && valueSitterNode[0] != nil {
			paramNames = extractLambdaParamNames(valueSitterNode[0], c.source)
		}
		return c.nixFuncTypeToASTWithNames(ft, nil, loc, paramNames)
	}
	return c.nixTypeToAST(sig.NixType, loc)
}

// extractLambdaParamNames walks a sitter lambda chain and extracts simple
// parameter names (not destructured { } patterns).
func extractLambdaParamNames(n *sitter.Node, source string) []string {
	var names []string
	cur := n
	for cur != nil && cur.Type() == "function_expression" {
		var paramNode *sitter.Node
		var body *sitter.Node
		for i := 0; i < int(cur.NamedChildCount()); i++ {
			child := cur.NamedChild(i)
			switch child.Type() {
			case "identifier":
				paramNode = child
			case "formals":
				// Destructured pattern — stop extracting
				return names
			default:
				body = child
			}
		}
		if paramNode != nil {
			names = append(names, source[paramNode.StartByte():paramNode.EndByte()])
		}
		cur = body
	}
	return names
}
