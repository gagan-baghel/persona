package program

import (
	portable "github.com/nwverse/persona/server/extensions/mail"
)

const textFromEntityMaxDepth = portable.TextFromEntityMaxDepth

const snippetRunes = portable.SnippetRunes
const snippetBytes = portable.SnippetBytes

var snippetOf = portable.SnippetOf

func textFromRaw(raw []byte) string { return portable.TextFromRaw(raw) }

func stripHTML(s string) string { return portable.StripHTML(s) }

func truncateRunes(s string, n int) string { return portable.TruncateRunes(s, n) }

// PlainText flattens an HTML message for preview.
func PlainText(html string) string { return portable.PlainText(html) }

// ReadableText preserves paragraphs and list items for reading.
func ReadableText(html string) string { return portable.ReadableText(html) }
