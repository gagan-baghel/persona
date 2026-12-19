package cardpolicy

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
)

func TestInteractionAnswerItemsRejectCommaJoinedOption(t *testing.T) {
	ix := proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "Which options?",
		MultiSelect: true, Options: []proto.QuestionOption{{Label: "A"}, {Label: "B"}, {Label: "C"}}}}}
	_, err := AnswerRaw(ix, nil, json.RawMessage(`[{"question":"Which options?","options":["A, C"]}]`))
	if err == nil || !strings.Contains(err.Error(), "not one of") {
		t.Fatalf("error = %v", err)
	}
}

func TestOptionlessAnswersRejectEmptyAndMultipleTexts(t *testing.T) {
	ix := proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "Explain the scope"}}}
	for _, answer := range []any{"", " \n ", []string{}, []string{"one", "two"}, 42, nil} {
		raw, _ := json.Marshal(map[string]any{"Explain the scope": answer})
		if got, err := Answers(ix, raw); err == nil {
			t.Fatalf("accepted invalid text %#v: %v", answer, got)
		}
	}
}

func TestScreenPickAcceptsSingleAnswerWithoutQuestion(t *testing.T) {
	ix := proto.Interaction{Kind: proto.IxScreen, Dialog: &screen.Dialog{Options: []screen.Option{{Key: "1", Label: "Yes"}}}}
	if picked, err := ScreenPick(ix, json.RawMessage(`{"any key":"Yes"}`), nil); err != nil || picked.Key != "1" {
		t.Fatalf("blank question: picked=%+v err=%v", picked, err)
	}
}

// An answer that writes out exactly one option, its label then that option's own description ("label：description" as
// the delegation input lists it, or ":", a dash, the description in brackets, with quotes or padding), is that option's
// label (#3929). Anything else stays refused: another description or the model's own words after the label, a
// description alone, two options, a separator with nothing after it, or text that fits two options at once.
func TestInteractionAnswersTakeAnOptionWrittenOut(t *testing.T) {
	style := proto.Question{Question: "测试用哪种写法？", Options: []proto.QuestionOption{
		{Label: "表驱动", Description: "和这个包现有的测试一致"},
		{Label: "每个用例一个函数", Description: "失败时更好定位"},
		{Label: "不写"}}}
	twoReadings := proto.Question{Question: "哪个？", Options: []proto.QuestionOption{
		{Label: "A", Description: "B：C"}, {Label: "A：B", Description: "C"}}}
	commas := proto.Question{Question: "缓存策略？", Options: []proto.QuestionOption{
		{Label: "LRU", Description: "简单, 够用"}, {Label: "TTL"}}}
	pick := proto.Question{Question: "改哪些？", MultiSelect: true, Options: []proto.QuestionOption{
		{Label: "iOS", Description: "先修崩溃"}, {Label: "Android", Description: "再修列表"}, {Label: "Web"}}}
	ask := func(q proto.Question) proto.Interaction {
		return proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{q}}
	}
	for _, tc := range []struct {
		q    proto.Question
		in   any
		want string // "": refused
	}{
		{style, "表驱动", "表驱动"},
		{style, "表驱动：和这个包现有的测试一致", "表驱动"},
		{style, "表驱动: 和这个包现有的测试一致", "表驱动"},
		{style, "表驱动:和这个包现有的测试一致", "表驱动"},
		{style, "表驱动 - 和这个包现有的测试一致", "表驱动"},
		{style, "表驱动 —— 和这个包现有的测试一致", "表驱动"},
		{style, "表驱动 — 和这个包现有的测试一致", "表驱动"},
		{style, "表驱动（和这个包现有的测试一致）", "表驱动"},
		{style, "表驱动 (和这个包现有的测试一致)", "表驱动"},
		{style, "  表驱动：和这个包现有的测试一致\n", "表驱动"},
		{style, "表驱动：和这个包现有的测试一致。", "表驱动"},
		{style, "「表驱动」：和这个包现有的测试一致", "表驱动"},
		{style, `"表驱动": 和这个包现有的测试一致`, "表驱动"},
		{style, "“表驱动：和这个包现有的测试一致”", "表驱动"},
		{style, " 「表驱动」 ", "表驱动"},
		{style, "每个用例一个函数：失败时更好定位", "每个用例一个函数"},
		{commas, "LRU：简单, 够用", "LRU"},
		{pick, []string{"iOS：先修崩溃", "Web"}, "iOS, Web"},
		{pick, "Android（再修列表）", "Android"},

		{style, "表驱动：更好维护", ""},
		{style, "表驱动：失败时更好定位", ""},
		{style, "表驱动和这个包现有的测试一致", ""},
		{style, "表驱动：", ""},
		{style, "不写：", ""},
		{style, "不写：没必要", ""},
		{style, "和这个包现有的测试一致", ""},
		{style, "表驱", ""},
		{style, "表驱动：和这个包现有的测试一致；每个用例一个函数：失败时更好定位", ""},
		{style, "表驱动（和这个包现有的测试一致", ""},
		{twoReadings, "A：B：C", ""},
		{pick, []string{"iOS：先修崩溃", "Web：顺手"}, ""},
	} {
		raw, _ := json.Marshal(map[string]any{tc.q.Question: tc.in})
		got, err := Answers(ask(tc.q), raw)
		if tc.want == "" {
			if err == nil {
				t.Errorf("%q: answered %q, want it refused", tc.in, got[tc.q.Question])
			}
			continue
		}
		if err != nil || got[tc.q.Question] != tc.want {
			t.Errorf("%q: got %q %v, want %q", tc.in, got[tc.q.Question], err, tc.want)
		}
	}
}

func TestCheckOptionsAndAnswersPreserveLabelsContainingCommaSpace(t *testing.T) {
	single := proto.Question{
		Question: "Continue with rollout?",
		Options: []proto.QuestionOption{
			{Label: "Yes, proceed"},
			{Label: "No, skip"},
		},
	}
	multi := proto.Question{
		Question:    "Which safeguards should apply?",
		MultiSelect: true,
		Options: []proto.QuestionOption{
			{Label: "Yes, log metrics"},
			{Label: "No, skip email"},
			{Label: "Dry run"},
		},
	}

	if err := CheckOptions(single, "Yes, proceed"); err != nil {
		t.Fatalf("CheckOptions rejected single-select label with comma-space: %v", err)
	}
	if err := CheckOptions(single, "Yes, proceed, No, skip"); err == nil || !strings.Contains(err.Error(), "takes one option") {
		t.Fatalf("CheckOptions single-select multiple options = %v, want takes one option error", err)
	}

	singleRaw, err := AnswerRaw(
		proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{single}},
		nil,
		json.RawMessage(`[{"question":"Continue with rollout?","options":["Yes, proceed"]}]`),
	)
	if err != nil {
		t.Fatalf("AnswerRaw single-select failed: %v", err)
	}
	gotSingle, err := Answers(proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{single}}, singleRaw)
	if err != nil || gotSingle[single.Question] != "Yes, proceed" {
		t.Fatalf("Answers single-select = (%v, %v), want Yes, proceed", gotSingle, err)
	}

	multiRaw, err := AnswerRaw(
		proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{multi}},
		nil,
		json.RawMessage(`[{"question":"Which safeguards should apply?","options":["Yes, log metrics","No, skip email"]}]`),
	)
	if err != nil {
		t.Fatalf("AnswerRaw multi-select failed: %v", err)
	}
	gotMulti, err := Answers(proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{multi}}, multiRaw)
	if err != nil || gotMulti[multi.Question] != "Yes, log metrics, No, skip email" {
		t.Fatalf("Answers multi-select = (%v, %v), want both comma-containing options", gotMulti, err)
	}
	if err := CheckOptions(multi, "Yes, log metrics, Dry run"); err != nil {
		t.Fatalf("CheckOptions rejected multi-select comma-containing option: %v", err)
	}
	if err := CheckOptions(multi, "Yes, log metrics, Unknown"); err == nil {
		t.Fatal("CheckOptions accepted unknown option alongside comma-containing option")
	}
}

// A supervisor answers Claude Code's usage-limit question with a choice that waits, never with the one that spends
// the user's money (usage credits), whether it names that choice by label or by number.
func TestScreenPickLeavesUsageCreditsToTheOwner(t *testing.T) {
	b, err := os.ReadFile("../../screen/testdata/claude-limit-question.txt")
	if err != nil {
		t.Fatal(err)
	}
	ix := proto.Interaction{ID: "scr_box_s1", Kind: proto.IxScreen, Dialog: screen.ParseDialog(string(b))}
	q := ix.Dialog.Question
	for want, picks := range map[string][]string{"1": {"1", "Stop and wait for limit to reset"}, "2": {"2", "2. " + ix.Dialog.Options[1].Label}} {
		for _, pick := range picks {
			answers, _ := json.Marshal(map[string]string{q: pick})
			if o, err := ScreenPick(ix, answers, nil); err != nil || o.Key != want {
				t.Errorf("%q: %+v, %v", pick, o, err)
			}
		}
	}
	for _, pick := range []string{"3", "Switch to usage credits", "switch to usage credits", "3. Switch to usage credits"} {
		answers, _ := json.Marshal(map[string]string{q: pick})
		if o, err := ScreenPick(ix, answers, nil); err == nil || !strings.Contains(err.Error(), "only the user") {
			t.Errorf("%q picked %+v, %v", pick, o, err)
		}
	}
	// Another dialog's option that names credits is not the limit question's.
	other := proto.Interaction{Kind: proto.IxScreen, Dialog: &screen.Dialog{Question: "Pick one",
		Options: []screen.Option{{Key: "1", Label: "Show usage credits"}, {Key: "2", Label: "Cancel"}}}}
	if o, err := ScreenPick(other, json.RawMessage(`{"Pick one":"1"}`), nil); err != nil || o.Key != "1" {
		t.Errorf("other dialog: %+v, %v", o, err)
	}
}
