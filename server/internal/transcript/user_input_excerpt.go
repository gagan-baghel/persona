package transcript

import (
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

var (
	indexMetadata          = lazyre.New(`(?s)<ADDITIONAL_METADATA\b[^>]*>.*?(?:</ADDITIONAL_METADATA>|$)`)
	indexFeedback          = lazyre.New(`(?s)<persona-view-errors\b[^>]*>.*?(?:</persona-view-errors>|$)`)
	indexReminder          = lazyre.New(`(?s)<system-reminder\b[^>]*>.*?(?:</system-reminder>|$)`)
	indexAttributedContext = lazyre.New(`<` + compat.ContextPattern() + `[[:space:]]+[^>]*>`)
	indexComment           = lazyre.New(`(?s)<!--.*?(?:-->|$)`)
	indexPhotoBlock        = lazyre.New(`(?s)<attached_images>.*?(?:</attached_images>|$)`)
	indexFile              = lazyre.New(`<` + compat.FilePattern() + `\b[^>]*(?:>|$)(?:\s*</` + compat.FilePattern() + `>)?`)
	indexFilePath          = lazyre.New(`\s+path="[^"]+"`)
	indexImageChip         = lazyre.New(`\[Image #\d+\]`)
	indexInlineImage       = lazyre.New(`(?i)!\[[^\]\r\n]*\](?:\([^\r\n)]*(?:\)|$)|\[[^\]\r\n]*\])|<img\b[^>]*(?:>|$)`)
	indexImageData         = lazyre.New(`(?i)\bdata:image/[^\s<>'")]+`)
)

func withoutIndexMetadata(s string) string {
	s = dropTagged(clippedNote, clipNotePrefix, s)
	s = dropTagged(indexMetadata, "<ADDITIONAL_METADATA", s)
	s = dropTagged(indexFeedback, "<persona-view-errors", s)
	return dropTagged(indexReminder, "<system-reminder", s)
}

// inputIndexText unwraps the human input and decides whether it occupies a position.
// An attributed context still occupies an input position even when there are no words to preview.
func inputIndexText(raw string) (body string, present bool) {
	raw = withoutIndexMetadata(dropTagged(indexComment, "<!--", raw))
	body = StripInjected(raw)
	if request, ok := strings.CutPrefix(body, "<USER_REQUEST>"); ok {
		body, _, _ = strings.Cut(request, "</USER_REQUEST>")
	}
	body = strings.TrimSpace(body)
	present = body != "" || (strings.Contains(raw, "-context") && indexAttributedContext.MatchString(raw))
	return body, present
}

// inputIndexBody separates the user's text from attachment references as in the chat bubble.
func inputIndexBody(body string) (string, int) {
	attachments := 0
	if strings.Contains(body, "<attached_images>") {
		photos := map[string]struct{}{}
		body = indexPhotoBlock.ReplaceAllStringFunc(body, func(block string) string {
			block = strings.TrimSuffix(strings.TrimPrefix(block, "<attached_images>"), "</attached_images>")
			for line := range strings.SplitSeq(block, "\n") {
				line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "path:"))
				// Antigravity can write a relative photo path in the same block.
				if filepath.IsAbs(line) || strings.HasPrefix(line, "~") || filepath.Ext(line) != "" {
					photos[filepath.Clean(line)] = struct{}{}
				}
			}
			return " "
		})
		attachments = len(photos)
	}
	if strings.Contains(body, "-file") {
		body = indexFile.ReplaceAllStringFunc(body, func(tag string) string {
			if indexFilePath.MatchString(tag) {
				attachments++
			}
			return " "
		})
	}
	body = dropTagged(indexImageChip, "[Image #", body)
	return strings.TrimSpace(withoutIndexImages(body)), attachments
}

const inputPreviewSep = " · "

func inputIndexPreview(body string) string {
	if !strings.Contains(body, ">") {
		return firstOwnPreviewLine(body)
	}
	var query string
	var comments []string
	var quoteBlock []string
	flushQuote := func() {
		if len(quoteBlock) == 0 {
			return
		}
		if excerpt := parseCommentBlockExcerpt(quoteBlock); excerpt != "" {
			comments = append(comments, excerpt)
		}
		quoteBlock = quoteBlock[:0]
	}
	for line := range strings.SplitSeq(body, "\n") {
		if unquoted, ok := stripQuotePrefix(line); ok {
			quoteBlock = append(quoteBlock, unquoted)
			continue
		}
		flushQuote()
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && query == "" {
			query = trimmed
		}
	}
	flushQuote()
	if len(comments) == 0 {
		return clipInputPreview(query, proto.InputPreviewRunes)
	}
	commentSummary := strings.Join(comments, inputPreviewSep)
	if query == "" {
		return clipInputPreview(commentSummary, proto.InputPreviewRunes)
	}
	return combineInputPreview(query, commentSummary, proto.InputPreviewRunes)
}

func firstOwnPreviewLine(body string) string {
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		return clipInputPreview(line, proto.InputPreviewRunes)
	}
	return ""
}

func clipInputPreview(s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 {
		return ""
	}
	if textfmt.Cut(s, maxRunes) != s {
		return strings.Clone(textfmt.Clip(s, maxRunes-1))
	}
	return strings.Clone(s)
}

func combineInputPreview(query, commentSummary string, maxRunes int) string {
	sepRunes := utf8.RuneCountInString(inputPreviewSep)
	qRunes := utf8.RuneCountInString(query)
	cRunes := utf8.RuneCountInString(commentSummary)
	if qRunes+sepRunes+cRunes <= maxRunes {
		return query + inputPreviewSep + commentSummary
	}
	avail := maxRunes - sepRunes
	if avail <= 1 {
		return clipInputPreview(query, maxRunes)
	}
	half := avail / 2
	qBudget, cBudget := avail-half, half
	if qRunes <= half {
		qBudget = qRunes
		cBudget = avail - qRunes
	} else if cRunes <= half {
		cBudget = cRunes
		qBudget = avail - cRunes
	}
	return clipInputPreview(query, qBudget) + inputPreviewSep + clipInputPreview(commentSummary, cBudget)
}

func stripQuotePrefix(line string) (string, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	rest, ok := strings.CutPrefix(trimmed, ">")
	if !ok {
		return "", false
	}
	rest = strings.TrimPrefix(rest, " ")
	return strings.TrimSuffix(rest, "\r"), true
}

func parseCommentHeader(line string) (string, bool) {
	line = strings.TrimSpace(line)
	for _, kind := range []string{"Comment", "Code comment", "Element comment"} {
		rest, ok := strings.CutPrefix(line, kind+" ")
		if !ok || rest == "" {
			continue
		}
		allDigits := true
		for i := 0; i < len(rest); i++ {
			if rest[i] < '0' || rest[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return kind, true
		}
	}
	return "", false
}

func openBacktickFence(line string) (string, bool) {
	n := 0
	for n < len(line) && line[n] == '`' {
		n++
	}
	if n < 3 {
		return "", false
	}
	return line[:n], true
}

func parseCommentBlockExcerpt(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	kind, ok := parseCommentHeader(lines[0])
	if !ok {
		return ""
	}
	i := 1
	switch kind {
	case "Comment":
		if i < len(lines) && strings.HasPrefix(lines[i], "Attached images for this comment (positions in this message): ") {
			i++
		}
		if i+1 < len(lines) && strings.HasPrefix(lines[i], "Source reply: ") && strings.HasPrefix(lines[i+1], "Image: ") {
			src := strings.TrimSpace(strings.TrimPrefix(lines[i+1], "Image: "))
			if note := textfmt.OneLine(strings.Join(lines[i+2:], "\n")); note != "" {
				return note
			}
			if base := filepath.Base(src); base != "." && base != "/" && base != "" {
				return base
			}
			return textfmt.OneLine(src)
		}
		if i < len(lines) && strings.TrimSpace(lines[i]) == "Selected text:" {
			i++
		}
		var selected []string
		for i < len(lines) {
			quoted, isQuote := stripQuotePrefix(lines[i])
			if !isQuote {
				break
			}
			selected = append(selected, quoted)
			i++
		}
		var fileLoc string
		if i < len(lines) && strings.HasPrefix(lines[i], "File: ") {
			fileLoc = strings.TrimSpace(strings.TrimPrefix(lines[i], "File: "))
			i++
			// The optional anchor is metadata only in the slot immediately after the file location.
			if i < len(lines) && strings.HasPrefix(lines[i], "Markdown anchor: ") {
				i++
			}
		}
		if note := textfmt.OneLine(strings.Join(lines[i:], "\n")); note != "" {
			return note
		}
		if sel := textfmt.OneLine(strings.Join(selected, "\n")); sel != "" {
			return sel
		}
		return textfmt.OneLine(fileLoc)

	case "Code comment":
		var fileLoc string
		for ; i < len(lines); i++ {
			if _, isFence := openBacktickFence(lines[i]); isFence {
				break
			}
			if v, found := strings.CutPrefix(lines[i], "File: "); found {
				fileLoc = strings.TrimSpace(v)
			}
		}
		var codeFirstLine string
		if i < len(lines) {
			if fence, isFence := openBacktickFence(lines[i]); isFence {
				for i++; i < len(lines) && strings.TrimSpace(lines[i]) != fence; i++ {
					if codeFirstLine == "" {
						codeFirstLine = textfmt.OneLine(lines[i])
					}
				}
				if i < len(lines) {
					i++
				}
			}
		}
		if note := textfmt.OneLine(strings.Join(lines[i:], "\n")); note != "" {
			return note
		}
		if fileLoc != "" {
			return textfmt.OneLine(fileLoc)
		}
		return codeFirstLine

	case "Element comment":
		var page, selector, component, text string
		for ; i < len(lines); i++ {
			if _, isFence := openBacktickFence(lines[i]); isFence {
				break
			}
			switch {
			case strings.HasPrefix(lines[i], "Page: "):
				page = strings.TrimSpace(strings.TrimPrefix(lines[i], "Page: "))
			case strings.HasPrefix(lines[i], "Element: "):
				selector = strings.TrimSpace(strings.TrimPrefix(lines[i], "Element: "))
			case strings.HasPrefix(lines[i], "Component: "):
				v := strings.TrimSpace(strings.TrimPrefix(lines[i], "Component: "))
				if name, _, found := strings.Cut(v, " ("); found {
					v = strings.TrimSpace(name)
				}
				component = v
			case strings.HasPrefix(lines[i], "Text: "):
				text = strings.TrimSpace(strings.TrimPrefix(lines[i], "Text: "))
			}
		}
		if i < len(lines) {
			if fence, isFence := openBacktickFence(lines[i]); isFence {
				for i++; i < len(lines) && strings.TrimSpace(lines[i]) != fence; i++ {
				}
				if i < len(lines) {
					i++
				}
			}
		}
		if note := textfmt.OneLine(strings.Join(lines[i:], "\n")); note != "" {
			return note
		}
		return textfmt.OneLine(textfmt.FirstNonEmpty(component, selector, text, page))
	}
	return ""
}

func inputIndexAnswer(items []proto.Item) string {
	var answer strings.Builder
	left := proto.InputAnswerRunes
	progress := ""
	for _, it := range items {
		if it.Wake {
			break // a wake opens a different exchange with no human input
		}
		if it.Role != "assistant" || it.Kind != proto.KindText || it.ToolUseID != "" || it.From != "" ||
			it.Injected != nil || it.Source != nil || it.SupervisionUser || it.CodexHeartbeatQuiet || it.IsError {
			continue
		}
		if it.Narration && answer.Len() > 0 {
			continue
		}
		prose := inputIndexProse(it.Text)
		if prose == "" || ReplyPlaceholder(prose) {
			continue
		}
		if it.Narration {
			progress = strings.TrimSpace(textfmt.Cut(prose, proto.InputAnswerRunes))
			continue
		}
		if answer.Len() > 0 {
			answer.WriteByte(' ')
			left--
		}
		head := strings.TrimSpace(textfmt.Cut(prose, left))
		answer.WriteString(head)
		left -= utf8.RuneCountInString(head)
		if head != prose || left < 2 {
			break
		}
	}
	if answer.Len() == 0 {
		return progress
	}
	return answer.String()
}

func inputIndexProse(raw string) string {
	raw = StripInjected(withoutIndexMetadata(raw))
	raw = dropTagged(indexPhotoBlock, "<attached_images>", raw)
	raw = dropTagged(indexFile, "-file", raw)
	prose := textfmt.MarkdownProse(raw)
	// A clipped inline comment can survive Markdown parsing as ordinary text.
	prose = dropTagged(indexComment, "<!--", prose)
	return textfmt.OneLine(withoutIndexImages(prose))
}

func withoutIndexImages(s string) string {
	if strings.Contains(s, "![") || strings.Contains(s, "<") {
		s = indexInlineImage.ReplaceAllString(s, " ")
	}
	if strings.Contains(s, ":") {
		s = indexImageData.ReplaceAllString(s, " ")
	}
	return s
}
