package node

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/screen"
)

// A message to a Codex in a terminal on Windows (#19710). The terminal there (ConPTY, under Orca and herdr alike)
// hands Codex a paste as key presses, and Codex gathers them into one paste only once they stop coming: an Enter that
// comes among them goes into the paste instead of submitting it. The hosts' prompt presses Enter on a timer
// (orcaPasteGap: 150 ms and 10 ms a line, at most 1 s), which a long message outlasts: checked live on Windows 11 with
// Orca 1.4.287 and Codex 0.164, a 15-line message still showed nothing in the box when its Enter went, then sat
// there unsent. So on Windows the message goes in as Codex's first message and its answers do (codex_start_input.go,
// codexType): one paste, then one Enter once the box shows all of it. The confirmation after it (codexSubmitted)
// stays read-only.

// codexWaitsForPaste: a Codex send pastes and presses Enter itself, once the box shows the paste (Windows:
// keysPaste). Elsewhere a terminal delivers the paste whole and the host's prompt goes in as before. A var for tests.
var codexWaitsForPaste = keysPaste

// keysPaste: this system's terminals hand a program a paste as key presses (Windows' ConPTY).
func keysPaste() bool { return runtime.GOOS == "windows" }

// codexPasteShowBase is how long the box may take to show a paste, and codexPastePerRune the time added for each
// character of it: Windows took about 0.8 ms a character to show a paste of 800 (Orca 1.4.287, Codex 0.164); twice
// that keeps room for a busier machine. Vars for tests.
var (
	codexPasteShowBase = 2 * time.Second
	codexPastePerRune  = 2 * time.Millisecond
)

// codexPasteShowMax caps the wait for the longest messages.
const codexPasteShowMax = 30 * time.Second

// codexPasteShowWait is how long codexPasteSubmit waits for the box to show text.
func codexPasteShowWait(text string) time.Duration {
	return min(codexPasteShowBase+time.Duration(len([]rune(text)))*codexPastePerRune, codexPasteShowMax)
}

// codexPasteSubmit pastes text into Codex's box (checked empty by codexReady) and presses Enter once, when two looks in
// a row show all of it there (codexBoxShows): the keys have stopped coming, so the Enter is not taken into the paste.
// A refusal before the paste typed nothing. If the box does not show the text in codexPasteShowWait, nothing is
// pressed and delivery is unknown: the text may sit in the box.
func (n *Node) codexPasteSubmit(ctx context.Context, pane, text string) error {
	if err := n.sendText(ctx, pane, pasteStart+inertControls(text)+pasteEnd); err != nil {
		return err
	}
	wait := codexPasteShowWait(text)
	deadline := time.Now().Add(wait)
	for shown := 0; shown < 2; {
		if !sleepCtx(ctx, codexStep) {
			return uncertain(ctx.Err())
		}
		s, err := n.codexScreen(ctx, pane)
		if err != nil {
			if errors.Is(err, errTerminalFinished) {
				n.refreshFinishedHerdrPane(pane)
			}
			return uncertain(err)
		}
		if s.View == screen.CodexComposer && codexBoxShows(s.Draft, text) {
			shown++
			continue
		}
		shown = 0
		if time.Now().After(deadline) {
			return uncertain(errors.New(i18n.T(i18n.From(ctx), "node-terminal-input.codex_paste_unseen",
				i18n.Args{"seconds": max(1, int(wait.Round(time.Second).Seconds()))})))
		}
	}
	err := n.sendKeys(ctx, pane, "enter")
	if errors.Is(err, errTerminalFinished) {
		n.refreshFinishedHerdrPane(pane)
	}
	return uncertain(err)
}

// codexBoxShows: the box holds all of text, as the first message's check reads it (codexFirstPromptShown: the text
// itself, or Codex's [Pasted Content N chars] chips that add up to it), or a box too short for it shows its end
// (codexBoxEndShown); with at most Codex's status row under it. Orca hands a screen back without its blank rows, and
// Codex hides "? for shortcuts" while its box holds text, so the status row reads as the draft's last row there. It is
// set aside only when everything above it is the message.
func codexBoxShows(draft, text string) bool {
	rows := strings.Split(draft, "\n")
	for k := 0; k <= screen.CodexStatusWrapRows && k < len(rows); k++ {
		if k > 0 && !screen.CodexStatusRow(rows[len(rows)-k:]...) {
			continue
		}
		box := rows[:len(rows)-k]
		if codexFirstPromptShown(strings.Join(box, "\n"), text) || codexBoxEndShown(box, text) {
			return true
		}
	}
	return false
}

// codexBoxTailRows is how many rows a box must show of a message's end for codexBoxEndShown.
const codexBoxTailRows = 8

// codexBoxEndShown: the box shows the end of text, and nothing else, over at least codexBoxTailRows rows. Codex's box
// grows only so tall, then shows its last rows, where the cursor is: a message of many short lines, under the size
// Codex folds into a chip, shows only its end (live: lines 5 to 40 of 40). A paste's end shows only once all of it is
// in, so that end is enough to press Enter on. A box of a few rows is not taken for it: a part of the paste that came
// first could end as the message does when the message repeats itself.
func codexBoxEndShown(box []string, text string) bool {
	rows := 0
	for _, r := range box {
		if strings.TrimSpace(r) != "" {
			rows++
		}
	}
	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	return rows >= codexBoxTailRows && strings.HasSuffix(squash(text), squash(strings.Join(box, "\n")))
}
