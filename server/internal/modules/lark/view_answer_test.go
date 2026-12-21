package lark

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

const visualChartAnswer = `复利的核心是利滚利。

` + "```persona-view" + `
{"title":"复利对比","fallback":"十年后复利 21589 元，单利 18000 元。","sections":[{"items":[{"type":"chart","kind":"line","series":[{"name":"复利","points":[{"label":"1","value":10800},{"label":"10","value":21589}]}]}]}]}
` + "```" + `

结论：复利多出约 3589 元。`

func TestAnswerCardsNativePersonaView(t *testing.T) {
	cards := answerCards(t.Context(), i18n.ZhHans, nil, visualChartAnswer, false, nil, "FOOT-MARK", nil, nil)
	if len(cards) < 2 {
		t.Fatalf("expected prose + visual cards, got %d", len(cards))
	}
	var visual *botAnswerCard
	for i := range cards {
		_, js := cardTags(t, cards[i])
		if strings.Contains(js, `"tag":"chart"`) {
			visual = &cards[i]
		}
	}
	if visual == nil {
		t.Fatalf("no native chart card among %d cards", len(cards))
	}
	if !strings.Contains(visual.fallback, "21589") {
		t.Fatalf("visual card fallback should carry the view fallback: %q", visual.fallback)
	}
	last := cards[len(cards)-1]
	if last.card.JSON() != visual.card.JSON() {
		// visual card must be last (it carries the foot)
		t.Fatalf("visual card should be the final card")
	}
	if !strings.Contains(last.card.JSON(), "FOOT-MARK") {
		t.Fatalf("foot should move to the final visual card: %s", last.card.JSON())
	}
	// The prose still carries the plain-text fallback and the conclusion.
	prose := cards[0]
	if !strings.Contains(prose.fallback, "21589") {
		t.Fatalf("prose fallback lost the view summary: %q", prose.fallback)
	}
}

const visualDiagramAnswer = `流程如下。

` + "```persona-view" + `
{"title":"流程","fallback":"A flows to B.","sections":[{"items":[{"type":"diagram","alt":"flow diagram","view_box":[0,0,100,60],"nodes":[{"kind":"rect","x":5,"y":5,"w":40,"h":30}]}]}]}
` + "```" + `

完。`

type fakeAnswerDiagramUploader struct {
	key   string
	calls int
	name  string
	png   bool
	fail  bool
}

func (u *fakeAnswerDiagramUploader) UploadImage(_ context.Context, filename string, data []byte) (string, error) {
	u.calls++
	u.name = filename
	u.png = len(data) >= 8 && string(data[1:4]) == "PNG"
	if u.fail {
		return "", errors.New("upload failed")
	}
	return u.key, nil
}

func TestAnswerCardsDiagramImage(t *testing.T) {
	t.Run("request uploader emits companion img", func(t *testing.T) {
		up := &fakeAnswerDiagramUploader{key: "img_v2_answerkey1234567890abc"}
		cards := answerCards(t.Context(), i18n.ZhHans, nil, visualDiagramAnswer, false, nil, "", nil, up)
		if len(cards) != 2 {
			t.Fatalf("prose + diagram cards = %d, want 2", len(cards))
		}
		_, js := cardTags(t, cards[1])
		if !strings.Contains(js, `"tag":"img"`) || !strings.Contains(js, up.key) {
			t.Fatalf("diagram card has no uploaded img: %s", js)
		}
		if up.calls != 1 || up.name != "diagram.png" || !up.png {
			t.Fatalf("upload = calls %d, name %q, PNG %v", up.calls, up.name, up.png)
		}
		if !strings.Contains(cards[0].fallback, "A flows to B.") {
			t.Fatalf("prose lost the diagram fallback: %q", cards[0].fallback)
		}
	})

	t.Run("nil uploader keeps text fallback", func(t *testing.T) {
		cards := answerCards(t.Context(), i18n.ZhHans, nil, visualDiagramAnswer, false, nil, "", nil, nil)
		if len(cards) != 1 {
			t.Fatalf("text-only answer cards = %d, want 1", len(cards))
		}
		if strings.Contains(cards[0].card.JSON(), `"tag":"img"`) || !strings.Contains(cards[0].fallback, "A flows to B.") {
			t.Fatalf("nil uploader must keep prose fallback without img: %q", cards[0].fallback)
		}
	})

	t.Run("upload error fails open", func(t *testing.T) {
		up := &fakeAnswerDiagramUploader{fail: true}
		cards := answerCards(t.Context(), i18n.ZhHans, nil, visualDiagramAnswer, false, nil, "", nil, up)
		if up.calls != 1 || len(cards) != 1 || !strings.Contains(cards[0].fallback, "A flows to B.") {
			t.Fatalf("upload failure broke the prose answer: calls %d, cards %d", up.calls, len(cards))
		}
	})

	// feishuSink.answer lays the same answer out up to three times (unified probe,
	// final cards, worker fallback) with one request-scoped uploader: the diagram
	// must be rasterized and uploaded once, not once per pass.
	t.Run("repeated layout passes upload once", func(t *testing.T) {
		up := &fakeAnswerDiagramUploader{key: "img_v2_answerkey1234567890abc"}
		scoped := botcard.DiagramImageUploaderForOwnerDM(up, map[string]string{}, false)
		for pass := 0; pass < 3; pass++ {
			cards := answerCards(t.Context(), i18n.ZhHans, nil, visualDiagramAnswer, false, nil, "", nil, scoped)
			if len(cards) != 2 || !strings.Contains(cards[1].card.JSON(), up.key) {
				t.Fatalf("pass %d lost the diagram image", pass)
			}
		}
		if up.calls != 1 {
			t.Fatalf("uploads = %d, want 1 across three layout passes", up.calls)
		}
	})
}

func TestAnswerCardsPersonaCardStaysText(t *testing.T) {
	answer := "```persona-card\n" + `{"type":"line","title":"趋势","unit":"元","points":[{"label":"1","value":1},{"label":"2","value":3}]}` + "\n```\n正文"
	cards := answerCards(t.Context(), i18n.ZhHans, nil, answer, false, nil, "", nil, nil)
	for _, c := range cards {
		if strings.Contains(c.card.JSON(), `"tag":"chart"`) {
			t.Fatalf("legacy persona-card must stay text in this slice: %s", c.card.JSON())
		}
	}
}

func TestAnswerCardsInvalidViewKeepsTextOnly(t *testing.T) {
	answer := "```persona-view\n{not json}\n```\n正文"
	cards := answerCards(t.Context(), i18n.ZhHans, nil, answer, false, nil, "FOOT", nil, nil)
	if len(cards) != 1 {
		t.Fatalf("invalid view should add no card, got %d", len(cards))
	}
	if !strings.Contains(cards[len(cards)-1].card.JSON(), "FOOT") {
		t.Fatal("foot stays on the only prose card")
	}
}

func TestAnswerCardsFootInFallbackText(t *testing.T) {
	cards := answerCards(t.Context(), i18n.ZhHans, nil, visualChartAnswer, false, nil, "FOOT-MARK", nil, nil)
	last := cards[len(cards)-1]
	if !strings.Contains(last.fallback, "FOOT-MARK") {
		t.Fatalf("last card markdown fallback must carry foot: %q", last.fallback)
	}
}

// TestUnifiedFallbackFootNotDoubled mirrors the unified-mode composition in turn.go: the single
// card's fallback already carries the foot, so the caller must not append it a second time.
func TestUnifiedFallbackFootNotDoubled(t *testing.T) {
	const foot = "FOOT-MARK"
	cards := answerCards(t.Context(), i18n.ZhHans, nil, "短答案正文", false, nil, foot, nil, nil)
	if len(cards) != 1 {
		t.Fatalf("expected one prose card, got %d", len(cards))
	}
	finAnswer := cards[0].fallback // turn.go now uses this directly
	if n := strings.Count(finAnswer, foot); n != 1 {
		t.Fatalf("foot must appear once in unified answer, got %d: %q", n, finAnswer)
	}
}

func TestAnswerCardsTotalBudgetWithCompanions(t *testing.T) {
	// A long prose answer fills all five slots: no companion cards are appended.
	long := "# 长答案\n" + strings.Repeat("## 节\n"+strings.Repeat("字", 3000)+"\n", 12) + "\n" + visualChartAnswer
	cards := answerCards(t.Context(), i18n.ZhHans, nil, long, false, nil, "", nil, nil)
	if len(cards) > botAnswerCards {
		t.Fatalf("total cards %d exceed cap %d", len(cards), botAnswerCards)
	}
	for _, c := range cards {
		if strings.Contains(c.card.JSON(), `"tag":"chart"`) {
			t.Fatal("companion must not be appended when prose fills the budget")
		}
	}

	// Short prose + three valid views stays within the five-card total.
	var sb strings.Builder
	sb.WriteString("短答案\n")
	for i := 0; i < 3; i++ {
		sb.WriteString("```persona-view\n")
		sb.WriteString(`{"fallback":"fb` + string(rune('a'+i)) + `","sections":[{"items":[{"type":"metric","label":"k","value":"` + string(rune('1'+i)) + `"}]}]}`)
		sb.WriteString("\n```\n")
	}
	cards = answerCards(t.Context(), i18n.ZhHans, nil, sb.String(), false, nil, "", nil, nil)
	if len(cards) > botAnswerCards {
		t.Fatalf("total cards %d exceed cap %d", len(cards), botAnswerCards)
	}
	var visuals int
	for _, c := range cards {
		if strings.Contains(c.card.JSON(), `"tag":"column_set"`) {
			visuals++
		}
	}
	if visuals != 3 {
		t.Fatalf("expected 3 companion KPI cards, got %d (total %d)", visuals, len(cards))
	}
}
