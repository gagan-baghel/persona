package visualevidence

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/decisionformat"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// ScreenshotElements renders the labeled screenshots and their fail-open text fallbacks.
func ScreenshotElements(l i18n.Lang, count int, withHeading bool, fields func(int) (label, caption, previewURL, imgKey, uploadError string)) []map[string]any {
	if count == 0 {
		return nil
	}
	var els []map[string]any
	limit := min(count, MaxScreenshots)
	var pendingLines []string
	headingAdded := false
	ensureHeading := func() {
		if withHeading && !headingAdded {
			pendingLines = append(pendingLines, i18n.T(l, "assistant-reports.decision_visual_screenshots_heading"))
			headingAdded = true
		}
	}
	flushLines := func() {
		if len(pendingLines) > 0 {
			els = append(els, botcard.MarkdownBlock(strings.Join(pendingLines, "\n")))
			pendingLines = nil
		}
	}
	for i := 0; i < limit; i++ {
		label, caption, previewURL, imgKey, uploadError := fields(i)
		label = decisionformat.ClipWordSafe(textfmt.OneLine(label), LabelMaxRunes)
		if label == "" {
			label = i18n.T(l, "assistant-reports.decision_visual_screenshot_default", i18n.Args{"n": i + 1})
		}
		caption = decisionformat.ClipWordSafe(textfmt.OneLine(caption), 140)
		safePreview, hasPreview := botcard.NormalizeVisualURL(strings.TrimSpace(previewURL))
		imgKey = strings.TrimSpace(imgKey)

		ensureHeading()
		if botcard.ValidImageKey(imgKey) {
			line := "**" + botcard.EscapeMarkdownSafe(label) + "**"
			if caption != "" {
				line += " — " + botcard.EscapeMarkdownSafe(caption)
			}
			if hasPreview {
				line += " · [" + botcard.EscapeMarkdownSafe(i18n.T(l, "assistant-reports.decision_visual_link_kind_preview")) + "](" + safePreview + ")"
			}
			pendingLines = append(pendingLines, line)
			flushLines()
			alt := label
			if caption != "" {
				alt = label + ": " + caption
			}
			if img := botcard.ImageBlock(imgKey, alt); img != nil {
				els = append(els, img)
			}
			continue
		}

		// Graceful degradation: never expose local filesystem paths, to-do image ids or raw OS errors.
		line := "- **" + botcard.EscapeMarkdownSafe(label) + "**"
		if caption != "" {
			line += " — " + botcard.EscapeMarkdownSafe(caption)
		}
		if RejectCode(imgKey, uploadError) != "" {
			// Deterministically rejected bytes (#28548): a short "Image unavailable" marker next
			// to the label, never a path or machine id. A valid preview link still offers a way
			// to inspect the capture.
			line += " · " + botcard.EscapeMarkdownSafe(i18n.T(l, "assistant-reports.decision_visual_screenshot_unavailable_badge"))
		}
		if hasPreview {
			linkMD := "[" + botcard.EscapeMarkdownSafe(label) + "](" + safePreview + ")"
			line += " · " + i18n.T(l, "assistant-reports.decision_visual_screenshot_fallback_link", i18n.Args{"link": linkMD})
		} else if RejectCode(imgKey, uploadError) == "" {
			line += " · " + botcard.EscapeMarkdownSafe(i18n.T(l, "assistant-reports.decision_visual_screenshot_unavailable"))
		}
		pendingLines = append(pendingLines, line)
	}
	flushLines()
	return els
}
