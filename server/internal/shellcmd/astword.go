package shellcmd

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// ParseAST parses Bash syntax without executing the command.
func ParseAST(command string) (*syntax.File, error) {
	return syntax.NewParser().Parse(strings.NewReader(command), "")
}

// DecodeWord reads a shell word without executing it. lookup may substitute known variables.
// The static prefix ends at the first part whose value cannot be proven.
func DecodeWord(word *syntax.Word, lookup func(name string, quoted bool) (string, bool)) (value string, dynamic bool, staticPrefix string) {
	var out strings.Builder
	var prefixBuf strings.Builder
	prefixOpen := true
	markDynamic := func() {
		dynamic = true
		prefixOpen = false
	}
	writeLit := func(s string) {
		out.WriteString(s)
		if prefixOpen {
			prefixBuf.WriteString(s)
		}
	}
	var walkParts func(parts []syntax.WordPart, inDblQuotes bool)
	walkParts = func(parts []syntax.WordPart, inDblQuotes bool) {
		for _, part := range parts {
			switch p := part.(type) {
			case *syntax.Lit:
				var seg strings.Builder
				trailing := WriteUnescapedLiteral(&seg, p.Value, inDblQuotes)
				writeLit(seg.String())
				if trailing {
					markDynamic()
					out.WriteByte('$')
				}
			case *syntax.SglQuoted:
				if p.Dollar || inDblQuotes {
					markDynamic()
					out.WriteByte('$')
					continue
				}
				writeLit(p.Value)
			case *syntax.DblQuoted:
				if p.Dollar || inDblQuotes {
					markDynamic()
					out.WriteByte('$')
					continue
				}
				walkParts(p.Parts, true)
			case *syntax.ParamExp:
				if lookup != nil && isSimpleParamExp(p) {
					if value, ok := lookup(p.Param.Value, inDblQuotes); ok {
						writeLit(value)
						continue
					}
				}
				markDynamic()
				out.WriteByte('$')
			default:
				markDynamic()
				out.WriteByte('$')
			}
		}
	}
	if word != nil {
		walkParts(word.Parts, false)
	}
	return out.String(), dynamic, prefixBuf.String()
}

func isSimpleParamExp(p *syntax.ParamExp) bool {
	return p != nil &&
		p.Param != nil &&
		p.Param.Value != "" &&
		!p.Length &&
		!p.Width &&
		!p.Excl &&
		p.Index == nil &&
		p.Slice == nil &&
		p.Repl == nil &&
		p.Exp == nil &&
		p.Names == 0
}

// WriteUnescapedLiteral decodes POSIX shell backslash escapes in a syntax.Lit,
// matching shellcmd.Split: outside double quotes, every backslash escapes the
// next byte (and \<newline> disappears); inside double quotes, backslash
// escapes only ", \, $, `, and <newline>. A trailing bare backslash at the end
// of a Lit (such as EOF `lark-c\li\` or an unclosed `"foo\`) is dropped and
// reported so callers fail closed as dynamic.
func WriteUnescapedLiteral(out *strings.Builder, s string, inDblQuotes bool) (trailingEscape bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			if i+1 >= len(s) {
				return true
			}
			next := s[i+1]
			if next == '\n' {
				i++
				continue
			}
			if !inDblQuotes || next == '"' || next == '\\' || next == '$' || next == '`' {
				out.WriteByte(next)
				i++
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return false
}

// WritesFile reports whether this redirect opens a file for writing.
func WritesFile(op syntax.RedirOperator) bool {
	switch op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrInOut, syntax.ClbOut, syntax.RdrAll, syntax.AppAll:
		return true
	default:
		return false
	}
}
