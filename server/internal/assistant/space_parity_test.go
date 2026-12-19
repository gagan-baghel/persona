//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"strings"
	"testing"
)

// A conversation in a space reads the owner's standing memory as the assembler lets it through for its track (#13586
// scenes 1 and 2): its own track's entries and the owner's general ones, never a sensitive entry from another track,
// and nothing on a computer other than the owner's. The main snapshot (Agents, computers, tasks) stays out.
func TestSpaceContextCarriesReadOnlyStandingMemory(t *testing.T) {
	ctx := context.Background()
	s, _ := memoryExtensionService(t, true)
	text := s.Context(ctx, ContextParams{MachineID: "qa-machine", SessionID: "qa-plain-1"}).Text
	for _, want := range []string{extQAPlain.Text, extQAMain.Text} {
		if !strings.Contains(text, want) {
			t.Errorf("a space conversation's context lacks %q:\n%s", want, text)
		}
	}
	for _, leak := range []string{extQAFinance.Text, extQAFinanceUntagged.Text, extQAUnknown.Text} {
		if strings.Contains(text, leak) {
			t.Errorf("a space conversation's context carries another track's sensitive or unknown entry %q:\n%s", leak, text)
		}
	}
	if want := s.spaceContext(ctx, "qa-plain", "qa-plain-1"); !strings.HasPrefix(text, want) {
		t.Errorf("the space context no longer starts with its own short context:\n%s", text)
	}

	// The finance space's conversation gets its own track's finance entries.
	if text := s.Context(ctx, ContextParams{MachineID: "qa-machine", SessionID: "qa-finance-1"}).Text; !strings.Contains(text, extQAFinance.Text) {
		t.Errorf("the finance space's own entry is missing:\n%s", text)
	}

	// Another computer than the owner's never gets the owner's memory.
	if text := s.Context(ctx, ContextParams{MachineID: "qa-elsewhere", SessionID: "qa-plain-1"}).Text; strings.Contains(text, extQAMain.Text) {
		t.Errorf("a conversation on another computer got the owner's memory:\n%s", text)
	}
}

// A space's instructions carry the shared collaboration rules (Agents and other models through Persona, never a
// model's CLI run by hand; the space reaches no other conversation) in every language, and the work guide's form,
// sent beside them when the owner's work guide is on, points to the shared persona-work skill the node puts in.
func TestSpacePrepareSendsSharedWorkGuide(t *testing.T) {
	ctx := context.Background()
	s, f := spaceTrackService(t)
	s.devs = spaceDevs{fleetDevs: newFleetDevs()}
	e, ok := s.spaceTrack(ctx, "qa-plain")
	if !ok {
		t.Fatal("no qa-plain track")
	}
	for _, locale := range []string{"", "zh-Hans", "en", "ja"} {
		f.hello.Locale = locale
		md := s.spaceClaudeMD(ctx, "server", e, false)
		for _, rule := range []string{"`task_plan`", "`agent_start`", "`a2a_sessions`（`presets: true`）", "`a2a_send`", "不要自己在命令行里直接跑",
			"用户点名的模型照原话写进 `model`", "不要换模型，也不要少派一路", "确需跨空间或联系主对话时说明理由", "call the read tools directly"} {
			if !strings.Contains(md, rule) {
				t.Errorf("locale %q: the space baseline lacks %q", locale, rule)
			}
		}
		for _, legacy := range []string{"不要自己猜 `model` 的 ID", "不读、不联系别的空间和主对话的会话", "use the snapshot"} {
			if strings.Contains(md, legacy) {
				t.Errorf("locale %q: legacy rule %q still present", locale, legacy)
			}
		}
		if strings.Contains(md, "persona-work") {
			t.Errorf("locale %q: the baseline names a skill the node may not have put in", locale)
		}
		if guide := s.spaceClaudeMD(ctx, "server", e, true); !strings.Contains(guide, "`persona-work`") {
			t.Errorf("locale %q: the work guide form does not point to persona-work", locale)
		}
	}

	f.prepared = nil
	if _, err := s.prepareSpace(ctx, "server", "qa-plain"); err != nil {
		t.Fatal(err)
	}
	p := f.prepared[len(f.prepared)-1]
	guide, _ := p["work_guide_md"].(string)
	md, _ := p["claude_md"].(string)
	if !strings.Contains(guide, "`persona-work`") || strings.Contains(md, "persona-work") || p["space"] == nil {
		t.Fatalf("a space's prepare: work_guide_md %q, claude_md has the skill %v, space %v", guide, strings.Contains(md, "persona-work"), p["space"])
	}

	off := false
	setSettings(t, s, func(v *Settings) { v.WorkGuide = &off })
	f.prepared = nil
	if _, err := s.prepareSpace(ctx, "server", "qa-plain"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.prepared[len(f.prepared)-1]["work_guide_md"]; ok {
		t.Error("work_guide_md sent to a space while the owner's work guide is off")
	}
}
