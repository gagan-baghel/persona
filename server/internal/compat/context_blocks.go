package compat

import (
	"strings"
	"unicode/utf8"
)

// ContextBlock describes one top-level <persona-context> or legacy context block in text.
// Attrs is the raw slice between the tag name and '>' (empty or whitespace-only for a bare snapshot tag).
type ContextBlock struct {
	start   int
	openEnd int
	closeAt int
	end     int
	attrs   string
}

// Start returns the byte offset of the opening tag.
func (b ContextBlock) Start() int { return b.start }

// OpenEnd returns the byte offset immediately after the opening tag.
func (b ContextBlock) OpenEnd() int { return b.openEnd }

// CloseAt returns the byte offset of the closing tag.
func (b ContextBlock) CloseAt() int { return b.closeAt }

// End returns the byte offset immediately after the closing tag.
func (b ContextBlock) End() int { return b.end }

// Attrs returns the raw slice between the tag name and ">".
func (b ContextBlock) Attrs() string { return b.attrs }

type contextTagToken struct {
	start   int
	end     int
	isClose bool
	attrs   string
	rawName string
}

var legacyOpenTagRe = lazy(`^<persona-context([[:space:]>])`)
var legacyCloseTagRe = lazy(`^</persona-context([[:space:]>])`)
var legacyFileTagRe = lazy(`(</?)persona-(file)([[:space:]/>])`)

// HasContextTag reports whether s could contain a context block tag.
func HasContextTag(s string) bool {
	return strings.Contains(s, "-context")
}

// scanContextTags scans <persona-context ...> / legacy context opening and closing tags in a
// single linear O(len(s)) pass with quote-aware attribute scanning so ">" and "/>" inside quoted
// attribute values never terminate or misclassify a tag, and unclosed quotes never backtrack.
func scanContextTags(s string, fold, unicodeSpace bool) []contextTagToken {
	if fold {
		if !strings.ContainsRune(s, '<') {
			return nil
		}
	} else if !HasContextTag(s) {
		return nil
	}
	n := len(s)
	lastSq := strings.LastIndexByte(s, '\'')
	lastDq := strings.LastIndexByte(s, '"')
	names := ContextNames()
	isSpace := func(r rune) bool {
		if unicodeSpace {
			return isJSSpace(r)
		}
		return r < 128 && isASCIISpace(byte(r))
	}
	var tokens []contextTagToken
	for i := 0; i < n; {
		rel := strings.IndexByte(s[i:], '<')
		if rel < 0 {
			break
		}
		p := i + rel
		if p+1 < n && s[p+1] == '/' {
			matched := ""
			for _, name := range names {
				if agyHasPrefix(s[p+2:], name, fold) {
					matched = name
					break
				}
			}
			if matched != "" {
				after := p + 2 + len(matched)
				q := after
				for q < n {
					r, size := utf8.DecodeRuneInString(s[q:])
					if !isSpace(r) {
						break
					}
					q += size
				}
				if q < n && s[q] == '>' {
					tokens = append(tokens, contextTagToken{
						start:   p,
						end:     q + 1,
						isClose: true,
						rawName: s[p+2 : after],
					})
					i = q + 1
					continue
				}
			}
		} else {
			matched := ""
			for _, name := range names {
				if agyHasPrefix(s[p+1:], name, fold) {
					matched = name
					break
				}
			}
			if matched != "" {
				after := p + 1 + len(matched)
				if after < n {
					r, size := utf8.DecodeRuneInString(s[after:])
					if s[after] == '>' || isSpace(r) {
						q := after
						if s[q] != '>' {
							q += size
							var quote byte
							afterEq := false
							for q < n {
								ch := s[q]
								if quote != 0 {
									if ch == quote {
										quote = 0
									}
									q++
									continue
								}
								if ch == '=' {
									afterEq = true
									q++
									continue
								}
								if afterEq && (ch == '\'' && q < lastSq || ch == '"' && q < lastDq) {
									quote = ch
									afterEq = false
									q++
									continue
								}
								if ch == '>' || ch == '<' {
									break
								}
								if afterEq {
									r2, sz := utf8.DecodeRuneInString(s[q:])
									if !isSpace(r2) {
										afterEq = false
									}
									q += sz
									continue
								}
								q++
							}
						}
						if q < n && s[q] == '>' {
							if s[q-1] != '/' {
								tokens = append(tokens, contextTagToken{
									start:   p,
									end:     q + 1,
									attrs:   s[after:q],
									rawName: s[p+1 : after],
								})
							}
							i = q + 1
							continue
						}
						i = q
						continue
					}
				}
			}
		}
		i = p + 1
	}
	return tokens
}

// FindContextBlocks returns all top-level context blocks in s in linear O(len(s)) time.
//
// Matching is depth-aware so a block whose body contains unescaped nested <persona-context>...</persona-context>
// pairs stays whole instead of truncating at the inner closing tag. When a historical/unescaped block contains an
// unclosed literal opening tag (2 opens, 1 close), depth never returns to 0; the matcher falls back to the leftmost
// closing tag achieving the minimum positive depth so the outer block closes cleanly without swallowing subsequent
// valid blocks or trailing user text.
func FindContextBlocks(s string) []ContextBlock {
	return findContextBlocks(s, false)
}

func findContextBlocks(s string, unicodeSpace bool) []ContextBlock {
	tokens := scanContextTags(s, false, unicodeSpace)
	if len(tokens) < 2 {
		return nil
	}
	hasClose := false
	for _, tok := range tokens {
		if tok.isClose {
			hasClose = true
			break
		}
	}
	if !hasClose {
		return nil
	}
	m := len(tokens)
	bal := make([]int, m+1)
	for i, tok := range tokens {
		if tok.isClose {
			bal[i+1] = bal[i] - 1
		} else {
			bal[i+1] = bal[i] + 1
		}
	}
	match := make([]int, m)
	nextAtBal := make(map[int]int, m)
	minVal := m + 1
	minIdx := -1
	for i := m - 1; i >= 0; i-- {
		if tokens[i].isClose {
			v := bal[i+1]
			nextAtBal[v] = i
			if v <= minVal {
				minVal = v
				minIdx = i
			}
			match[i] = -1
			continue
		}
		if j, ok := nextAtBal[bal[i]]; ok {
			match[i] = j
		} else {
			match[i] = minIdx
		}
	}
	var blocks []ContextBlock
	for i := 0; i < m; {
		if tokens[i].isClose || match[i] < 0 {
			i++
			continue
		}
		j := match[i]
		blocks = append(blocks, ContextBlock{
			start:   tokens[i].start,
			openEnd: tokens[i].end,
			closeAt: tokens[j].start,
			end:     tokens[j].end,
			attrs:   tokens[i].attrs,
		})
		i = j + 1
	}
	return blocks
}

// FindLeadingContextBlocks returns the contiguous context blocks at the start of s (separated only by whitespace)
// and the byte offset immediately after the last leading block.
func FindLeadingContextBlocks(s string) ([]ContextBlock, int) {
	blocks := FindContextBlocks(s)
	if len(blocks) == 0 {
		return nil, 0
	}
	pos := 0
	count := 0
	for _, b := range blocks {
		if strings.TrimSpace(s[pos:b.start]) != "" {
			break
		}
		count++
		pos = b.end
	}
	return blocks[:count], pos
}

// StripContextBlocks replaces every top-level context block in s with replacement.
// When trimTrailingSpace is true, ASCII whitespace immediately following each removed block is also consumed.
func StripContextBlocks(s, replacement string, trimTrailingSpace bool) string {
	blocks := FindContextBlocks(s)
	if len(blocks) == 0 {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	prev := 0
	for _, b := range blocks {
		if b.start < prev {
			continue
		}
		out.WriteString(s[prev:b.start])
		out.WriteString(replacement)
		end := b.end
		if trimTrailingSpace {
			for end < len(s) && isASCIISpace(s[end]) {
				end++
			}
		}
		prev = end
	}
	out.WriteString(s[prev:])
	return out.String()
}

// StripSnapshotBlocks removes only top-level attribute-free (bare) context snapshot blocks and their trailing
// whitespace. Attributed context blocks (quote, forward, context, message-source, ...) are skipped whole so literal
// bare tags inside an attributed block can never steal the outer closing tag.
func StripSnapshotBlocks(s string) string {
	return stripSnapshotBlocks(s, false)
}

// StripSnapshotBlocksUnicode is StripSnapshotBlocks consuming Unicode/JS whitespace after each removed bare block.
func StripSnapshotBlocksUnicode(s string) string {
	return stripSnapshotBlocks(s, true)
}

func contextTagName(tag string) string {
	rest := strings.TrimPrefix(strings.TrimPrefix(tag, "</"), "<")
	if end := strings.IndexFunc(rest, func(r rune) bool { return r == '>' || isJSSpace(r) }); end >= 0 {
		return rest[:end]
	}
	return rest
}

func stripSnapshotBlocks(s string, unicodeSpace bool) string {
	blocks := findContextBlocks(s, unicodeSpace)
	if len(blocks) == 0 {
		return s
	}
	var out strings.Builder
	prev := 0
	changed := false
	for _, b := range blocks {
		if b.start < prev {
			continue
		}
		if unicodeSpace {
			if strings.TrimFunc(b.attrs, isJSSpace) != "" {
				continue
			}
		} else if strings.TrimSpace(b.attrs) != "" {
			continue
		}
		if contextTagName(s[b.start:b.openEnd]) != contextTagName(s[b.closeAt:b.end]) {
			continue
		}
		if !changed {
			out.Grow(len(s))
			changed = true
		}
		out.WriteString(s[prev:b.start])
		end := b.end
		if unicodeSpace {
			for end < len(s) {
				r, size := utf8.DecodeRuneInString(s[end:])
				if !isJSSpace(r) {
					break
				}
				end += size
			}
		} else {
			for end < len(s) && isASCIISpace(s[end]) {
				end++
			}
		}
		prev = end
	}
	if !changed {
		return s
	}
	out.WriteString(s[prev:])
	return out.String()
}

func isASCIISpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

// isJSSpace matches exact ECMAScript \s / String.prototype.trim whitespace (excluding U+0085 NEL, including U+FEFF BOM).
func isJSSpace(r rune) bool {
	switch {
	case r == ' ' || (r >= '\t' && r <= '\r'):
		return true
	case r < 0x00A0:
		return false
	case r == 0x00A0 || r == 0x1680 || r == 0x2028 || r == 0x2029 || r == 0x202F || r == 0x205F || r == 0x3000 || r == 0xFEFF:
		return true
	case r >= 0x2000 && r <= 0x200A:
		return true
	default:
		return false
	}
}
