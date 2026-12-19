package shellread

import (
	"strings"
	"unicode/utf8"
)

const (
	maxJqFilterBytes = 512
	maxJqFilterDepth = 16
)

var (
	// jqSafeZeroArgBuiltins lists pure, side-effect-free zero-argument jq filters.
	jqSafeZeroArgBuiltins = map[string]bool{
		"keys": true, "keys_unsorted": true, "length": true, "type": true,
		"values": true, "empty": true, "first": true, "last": true,
		"reverse": true, "sort": true, "unique": true, "add": true,
		"min": true, "max": true, "tonumber": true, "tostring": true,
		"not": true, "ascii_downcase": true, "ascii_upcase": true,
		"flatten": true, "to_entries": true, "from_entries": true,
		"tojson": true, "fromjson": true,
		"arrays": true, "objects": true, "strings": true, "numbers": true,
		"booleans": true, "nulls": true, "scalars": true, "iterables": true,
		"trim": true, "ltrim": true, "rtrim": true,
		"floor": true, "ceil": true, "round": true, "fabs": true, "abs": true,
		"utf8bytelength": true,
	}

	// jqSafeExprArgBuiltins lists pure single-expression jq transforms/filters.
	jqSafeExprArgBuiltins = map[string]bool{
		"select": true, "map": true,
		"sort_by": true, "unique_by": true, "group_by": true,
		"min_by": true, "max_by": true,
		"first": true, "last": true,
	}

	// jqSafeStringArgBuiltins lists pure single-string-literal jq predicates.
	jqSafeStringArgBuiltins = map[string]bool{
		"has": true, "startswith": true, "endswith": true,
	}

	// jqSafeFormatters lists pure read-only @-format filters.
	jqSafeFormatters = map[string]bool{
		"@tsv": true, "@csv": true, "@json": true, "@text": true,
	}

	// jqKeywords are rejected as bare object-shorthand keys.
	jqKeywords = map[string]bool{
		"import": true, "include": true, "def": true, "module": true,
		"if": true, "then": true, "elif": true, "else": true, "end": true,
		"try": true, "catch": true, "reduce": true, "foreach": true,
		"as": true, "label": true, "break": true,
		"and": true, "or": true, "true": true, "false": true, "null": true,
	}
)

const (
	jqTokEOF uint8 = iota
	jqTokDot
	jqTokIdent
	jqTokString
	jqTokInt
	jqTokFloat
	jqTokFormat
	jqTokPipe
	jqTokComma
	jqTokAlt
	jqTokEq
	jqTokNeq
	jqTokLt
	jqTokLte
	jqTokGt
	jqTokGte
	jqTokLParen
	jqTokRParen
	jqTokLBrack
	jqTokRBrack
	jqTokLBrace
	jqTokRBrace
	jqTokColon
	jqTokQuestion
)

type jqTok struct {
	kind   uint8
	text   string
	spaced bool
}

func isJqIdentStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}

func isJqIdentPart(b byte) bool {
	return isJqIdentStart(b) || (b >= '0' && b <= '9')
}

func isJqDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func lexJqFilter(expr string) ([]jqTok, bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" || len(expr) > maxJqFilterBytes || !utf8.ValidString(expr) {
		return nil, false
	}
	// Globally forbid control characters, newlines, NUL, backslashes (including `\(...)`
	// string interpolation), variables (`$`), semicolons (`;`), single quotes, and backticks.
	for i := 0; i < len(expr); i++ {
		b := expr[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return nil, false
		}
		switch b {
		case '\\', '$', ';', '\'', '`':
			return nil, false
		}
	}

	var toks []jqTok
	i := 0
	for i < len(expr) {
		spaced := false
		for i < len(expr) && (expr[i] == ' ' || expr[i] == '\t') {
			spaced = true
			i++
		}
		if i >= len(expr) {
			break
		}
		ch := expr[i]
		switch {
		case ch == '.':
			if i+1 < len(expr) && expr[i+1] == '.' {
				return nil, false // reject `..` recursive descent
			}
			toks = append(toks, jqTok{kind: jqTokDot, text: ".", spaced: spaced})
			i++
		case ch == '"':
			start := i
			i++
			for i < len(expr) && expr[i] != '"' {
				i++
			}
			if i >= len(expr) {
				return nil, false // unterminated string
			}
			i++
			toks = append(toks, jqTok{kind: jqTokString, text: expr[start:i], spaced: spaced})
		case ch == '@':
			start := i
			i++
			if i >= len(expr) || !isJqIdentStart(expr[i]) {
				return nil, false
			}
			for i < len(expr) && isJqIdentPart(expr[i]) {
				i++
			}
			text := expr[start:i]
			if !jqSafeFormatters[text] {
				return nil, false
			}
			toks = append(toks, jqTok{kind: jqTokFormat, text: text, spaced: spaced})
		case isJqIdentStart(ch):
			start := i
			for i < len(expr) && isJqIdentPart(expr[i]) {
				i++
			}
			toks = append(toks, jqTok{kind: jqTokIdent, text: expr[start:i], spaced: spaced})
		case isJqDigit(ch) || ch == '-':
			start := i
			if ch == '-' {
				i++
				if i >= len(expr) || !isJqDigit(expr[i]) {
					return nil, false
				}
			}
			for i < len(expr) && isJqDigit(expr[i]) {
				i++
			}
			kind := jqTokInt
			if i < len(expr) && expr[i] == '.' {
				if i+1 >= len(expr) || !isJqDigit(expr[i+1]) {
					return nil, false
				}
				kind = jqTokFloat
				i++
				for i < len(expr) && isJqDigit(expr[i]) {
					i++
				}
			}
			if i < len(expr) && (isJqIdentStart(expr[i]) || expr[i] == '.') {
				return nil, false
			}
			toks = append(toks, jqTok{kind: kind, text: expr[start:i], spaced: spaced})
		case ch == '|':
			if i+1 < len(expr) && (expr[i+1] == '=' || expr[i+1] == '|') {
				return nil, false // reject `|=` update and `||`
			}
			toks = append(toks, jqTok{kind: jqTokPipe, text: "|", spaced: spaced})
			i++
		case ch == ',':
			toks = append(toks, jqTok{kind: jqTokComma, text: ",", spaced: spaced})
			i++
		case ch == '/':
			if i+1 >= len(expr) || expr[i+1] != '/' {
				return nil, false // reject lone `/` and `/=`
			}
			if i+2 < len(expr) && expr[i+2] == '=' {
				return nil, false // reject `//=` update
			}
			toks = append(toks, jqTok{kind: jqTokAlt, text: "//", spaced: spaced})
			i += 2
		case ch == '=':
			if i+1 >= len(expr) || expr[i+1] != '=' {
				return nil, false // reject `=` assignment
			}
			toks = append(toks, jqTok{kind: jqTokEq, text: "==", spaced: spaced})
			i += 2
		case ch == '!':
			if i+1 >= len(expr) || expr[i+1] != '=' {
				return nil, false
			}
			toks = append(toks, jqTok{kind: jqTokNeq, text: "!=", spaced: spaced})
			i += 2
		case ch == '<':
			if i+1 < len(expr) && expr[i+1] == '=' {
				toks = append(toks, jqTok{kind: jqTokLte, text: "<=", spaced: spaced})
				i += 2
			} else {
				toks = append(toks, jqTok{kind: jqTokLt, text: "<", spaced: spaced})
				i++
			}
		case ch == '>':
			if i+1 < len(expr) && expr[i+1] == '=' {
				toks = append(toks, jqTok{kind: jqTokGte, text: ">=", spaced: spaced})
				i += 2
			} else {
				toks = append(toks, jqTok{kind: jqTokGt, text: ">", spaced: spaced})
				i++
			}
		case ch == '(':
			toks = append(toks, jqTok{kind: jqTokLParen, text: "(", spaced: spaced})
			i++
		case ch == ')':
			toks = append(toks, jqTok{kind: jqTokRParen, text: ")", spaced: spaced})
			i++
		case ch == '[':
			toks = append(toks, jqTok{kind: jqTokLBrack, text: "[", spaced: spaced})
			i++
		case ch == ']':
			toks = append(toks, jqTok{kind: jqTokRBrack, text: "]", spaced: spaced})
			i++
		case ch == '{':
			toks = append(toks, jqTok{kind: jqTokLBrace, text: "{", spaced: spaced})
			i++
		case ch == '}':
			toks = append(toks, jqTok{kind: jqTokRBrace, text: "}", spaced: spaced})
			i++
		case ch == ':':
			if i+1 < len(expr) && expr[i+1] == ':' {
				return nil, false // reject `::` module separator
			}
			toks = append(toks, jqTok{kind: jqTokColon, text: ":", spaced: spaced})
			i++
		case ch == '?':
			if i+1 < len(expr) && expr[i+1] == '?' {
				return nil, false
			}
			toks = append(toks, jqTok{kind: jqTokQuestion, text: "?", spaced: spaced})
			i++
		default:
			return nil, false
		}
	}
	return toks, len(toks) > 0
}

type jqParser struct {
	toks  []jqTok
	pos   int
	depth int
}

func (p *jqParser) peek() jqTok {
	if p.pos >= len(p.toks) {
		return jqTok{kind: jqTokEOF}
	}
	return p.toks[p.pos]
}

func (p *jqParser) next() jqTok {
	t := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

func (p *jqParser) enter() bool {
	p.depth++
	return p.depth <= maxJqFilterDepth
}

func (p *jqParser) leave() {
	p.depth--
}

// isSafeJqFilterExpr enforces a depth-bounded allowlisted pure read-only jq subset
// covering everyday projections (field/index/slice/quoted-key paths, comma projections,
// array/object constructors, allowlisted pure builtins/formatters/type filters, and
// comparison/boolean/alternative operators) while rejecting imports, definitions,
// variables, loops/recursion, assignments, string interpolation, and unsafe builtins.
func isSafeJqFilterExpr(expr string) bool {
	toks, ok := lexJqFilter(expr)
	if !ok {
		return false
	}
	p := jqParser{toks: toks}
	return p.parsePipe(true) && p.pos == len(p.toks)
}

func (p *jqParser) parsePipe(allowComma bool) bool {
	if !p.parseStage(allowComma) {
		return false
	}
	for p.peek().kind == jqTokPipe {
		p.next()
		if !p.parseStage(allowComma) {
			return false
		}
	}
	return true
}

func (p *jqParser) parseStage(allowComma bool) bool {
	if allowComma {
		return p.parseComma()
	}
	return p.parseAlt()
}

func (p *jqParser) parseComma() bool {
	if !p.parseAlt() {
		return false
	}
	for p.peek().kind == jqTokComma {
		p.next()
		if !p.parseAlt() {
			return false
		}
	}
	return true
}

func (p *jqParser) parseAlt() bool {
	if !p.parseOr() {
		return false
	}
	for p.peek().kind == jqTokAlt {
		p.next()
		if !p.parseOr() {
			return false
		}
	}
	return true
}

func (p *jqParser) parseOr() bool {
	if !p.parseAnd() {
		return false
	}
	for p.peek().kind == jqTokIdent && p.peek().text == "or" {
		p.next()
		if !p.parseAnd() {
			return false
		}
	}
	return true
}

func (p *jqParser) parseAnd() bool {
	if !p.parseCmp() {
		return false
	}
	for p.peek().kind == jqTokIdent && p.peek().text == "and" {
		p.next()
		if !p.parseCmp() {
			return false
		}
	}
	return true
}

func isJqCmpTok(k uint8) bool {
	switch k {
	case jqTokEq, jqTokNeq, jqTokLt, jqTokLte, jqTokGt, jqTokGte:
		return true
	default:
		return false
	}
}

func (p *jqParser) parseCmp() bool {
	if !p.parsePostfix() {
		return false
	}
	if isJqCmpTok(p.peek().kind) {
		p.next()
		if !p.parsePostfix() {
			return false
		}
	}
	return true
}

func (p *jqParser) parsePostfix() bool {
	canPostfix, canDot, ok := p.parsePrimary()
	if !ok {
		return false
	}
	if !canPostfix {
		return true
	}
	lastWasQuestion := false
	for {
		t := p.peek()
		switch t.kind {
		case jqTokDot:
			if !canDot || t.spaced {
				return true
			}
			p.next()
			field := p.peek()
			if field.spaced || (field.kind != jqTokIdent && field.kind != jqTokString) {
				return false
			}
			p.next()
			lastWasQuestion = false
		case jqTokLBrack:
			if t.spaced {
				return true
			}
			if !p.parseBracketPostfix() {
				return false
			}
			canDot = true
			lastWasQuestion = false
		case jqTokQuestion:
			if t.spaced || lastWasQuestion {
				return false
			}
			p.next()
			lastWasQuestion = true
		default:
			return true
		}
	}
}

func (p *jqParser) parseBracketPostfix() bool {
	if p.next().kind != jqTokLBrack {
		return false
	}
	// Empty iterator: `[]`
	if p.peek().kind == jqTokRBrack {
		p.next()
		return true
	}
	// Quoted string key: `["content-type"]`
	if p.peek().kind == jqTokString {
		p.next()
		return p.next().kind == jqTokRBrack
	}
	// Numeric index `[0]`, `[-1]` or numeric slice `[0:5]`, `[:5]`, `[2:]`, `[-3:-1]`
	hasLeft := false
	if p.peek().kind == jqTokInt {
		p.next()
		hasLeft = true
	}
	if p.peek().kind == jqTokColon {
		p.next()
		hasRight := false
		if p.peek().kind == jqTokInt {
			p.next()
			hasRight = true
		}
		if !hasLeft && !hasRight {
			return false // reject `[:]`
		}
		return p.next().kind == jqTokRBrack
	}
	if !hasLeft {
		return false
	}
	return p.next().kind == jqTokRBrack
}

func (p *jqParser) parsePrimary() (canPostfix, canDot, ok bool) {
	t := p.peek()
	switch t.kind {
	case jqTokDot:
		p.next()
		nxt := p.peek()
		if !nxt.spaced && (nxt.kind == jqTokIdent || nxt.kind == jqTokString) {
			p.next()
		}
		return true, true, true
	case jqTokString, jqTokInt, jqTokFloat, jqTokFormat:
		p.next()
		return false, false, true
	case jqTokLParen:
		if !p.enter() {
			return false, false, false
		}
		defer p.leave()
		p.next()
		if !p.parsePipe(true) || p.next().kind != jqTokRParen {
			return false, false, false
		}
		return true, true, true
	case jqTokLBrack:
		if !p.enter() {
			return false, false, false
		}
		defer p.leave()
		p.next()
		if p.peek().kind == jqTokRBrack {
			p.next()
			return true, true, true
		}
		if !p.parsePipe(true) || p.next().kind != jqTokRBrack {
			return false, false, false
		}
		return true, true, true
	case jqTokLBrace:
		if !p.enter() {
			return false, false, false
		}
		defer p.leave()
		p.next()
		if p.peek().kind == jqTokRBrace {
			p.next()
			return true, true, true
		}
		for {
			if !p.parseObjectEntry() {
				return false, false, false
			}
			if p.peek().kind == jqTokComma {
				p.next()
				continue
			}
			if p.next().kind != jqTokRBrace {
				return false, false, false
			}
			return true, true, true
		}
	case jqTokIdent:
		name := t.text
		p.next()
		if name == "true" || name == "false" || name == "null" {
			return false, false, true
		}
		if p.peek().kind == jqTokLParen {
			if !p.enter() {
				return false, false, false
			}
			defer p.leave()
			p.next() // consume '('
			if jqSafeStringArgBuiltins[name] {
				if p.next().kind != jqTokString || p.next().kind != jqTokRParen {
					return false, false, false
				}
				return true, true, true
			}
			if jqSafeExprArgBuiltins[name] {
				if !p.parsePipe(true) || p.next().kind != jqTokRParen {
					return false, false, false
				}
				return true, true, true
			}
			return false, false, false
		}
		if jqSafeZeroArgBuiltins[name] {
			// Disallow direct `.field` immediately after a bare zero-arg builtin so
			// accidental filename operands like `keys.json` or `values.yaml` are rejected.
			return true, false, true
		}
		return false, false, false
	default:
		return false, false, false
	}
}

func (p *jqParser) parseObjectEntry() bool {
	key := p.peek()
	switch key.kind {
	case jqTokIdent:
		p.next()
		if p.peek().kind == jqTokColon {
			p.next()
			return p.parsePipe(false)
		}
		return !jqKeywords[key.text]
	case jqTokString:
		p.next()
		if p.peek().kind == jqTokColon {
			p.next()
			return p.parsePipe(false)
		}
		return true
	default:
		return false
	}
}
