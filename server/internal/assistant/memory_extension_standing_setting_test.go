package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Every legacy choice respects the fixed ceiling.
func TestMemoryExtensionStandingChoiceAssembles(t *testing.T) {
	ext := budgetEntries(memoryExtensionIDPrefix+"qa-", 40, 500) // 20000 bytes
	for _, c := range []struct {
		budget, kept int
	}{
		{4096, 8}, // 4000 of 4096
		{8192, 8},
		{16384, 8},
		{32768, 8},
		{1 << 20, 8},
	} {
		f := standingMain
		f.ExtensionStanding = c.budget
		a := assembleEntries(ext, f, knownGeneral)
		if got, want := entryIDList(a.Entries), budgetIDs(memoryExtensionIDPrefix+"qa-", 40-c.kept, 40); !slices.Equal(got, want) {
			t.Errorf("budget %d: %d entries %v, want %d", c.budget, len(got), got, c.kept)
		}
	}
}

// Multi-byte text at the boundary: an entry is carried whole or left out, never cut, so the section stays valid UTF-8 and within the budget to the byte; one exactly at the budget fits, one byte over does not.
func TestMemoryExtensionStandingChoiceUTF8Boundary(t *testing.T) {
	for _, budget := range memoryExtensionStandingOptions {
		f := standingMain
		f.ExtensionStanding = budget
		budget = min(budget, 4096)
		// 3-byte runes: an entry of exactly budget bytes is carried alone.
		exact := proto.AssistantEntry{ID: proto.AssistantEntryID(memoryExtensionIDPrefix + "qa-exact"), Text: strings.Repeat("记", budget/3) + strings.Repeat("a", budget%3)}
		if len(exact.Text) != budget {
			t.Fatalf("exact entry is %d bytes, want %d", len(exact.Text), budget)
		}
		if got := entryIDList(assembleEntries([]proto.AssistantEntry{exact}, f, knownGeneral).Entries); !slices.Equal(got, []string{string(exact.ID)}) {
			t.Errorf("budget %d: the entry of exactly the budget = %v", budget, got)
		}
		// One more 4-byte rune past it: left out whole, the smaller older one still goes.
		over := proto.AssistantEntry{ID: proto.AssistantEntryID(memoryExtensionIDPrefix + "qa-over"), Text: exact.Text[:budget-3] + "😀"}
		small := proto.AssistantEntry{ID: proto.AssistantEntryID(memoryExtensionIDPrefix + "qa-small"), Text: "记忆"}
		a := assembleEntries([]proto.AssistantEntry{small, over}, f, knownGeneral)
		if got := entryIDList(a.Entries); !slices.Equal(got, []string{string(small.ID)}) {
			t.Errorf("budget %d: one byte over = %v, want only the small one", budget, got)
		}
		// Mixed CJK entries: whole, valid, within the budget.
		var mixed []proto.AssistantEntry
		for i := range 200 {
			mixed = append(mixed, proto.AssistantEntry{ID: proto.AssistantEntryID(memoryExtensionIDPrefix + "qa-cjk-" + strconv.Itoa(i)), Text: strings.Repeat("原则画像", 10+i%7) + "😀"})
		}
		mixedBytes := 0
		for _, e := range mixed {
			mixedBytes += len(e.Text)
		}
		total := 0
		for _, e := range assembleEntries(mixed, f, knownGeneral).Entries {
			if !utf8.ValidString(e.Text) {
				t.Errorf("budget %d: %s is not valid UTF-8", budget, e.ID)
			}
			total += len(e.Text)
		}
		if total > budget || (mixedBytes > budget && total < budget-200) || (mixedBytes <= budget && total != mixedBytes) {
			t.Errorf("budget %d: carried %d of %d fixture bytes", budget, total, mixedBytes)
		}
	}
}

// Account for localized headers and stable row keys in the rendered section.
func TestMemoryExtensionStandingChoiceEndToEnd(t *testing.T) {
	ctx := context.Background()
	s, src := memoryExtensionService(t, true)
	var ext []wire.MemoryEntry
	for i := range 40 { // 40 × 500 = 20000 bytes, the oldest first
		ext = append(ext, wire.MemoryEntry{ID: fmt.Sprintf("qa-standing-%02d", i), Text: fmt.Sprintf("qa-%02d: ", i) + strings.Repeat("r", 500-len("qa-00: ")), Standing: true})
	}
	carried := func(t *testing.T) int {
		t.Helper()
		section := s.standingMemorySection(ctx, "qa-machine", "qa-main")
		if len(section) > 4096 {
			t.Fatalf("section uses %d bytes", len(section))
		}
		ctxText := s.Context(ctx, ContextParams{MachineID: "qa-machine", SessionID: "qa-main"}).Text
		n := 0
		for _, e := range ext {
			if strings.Contains(section, e.Text) {
				n++
				if !strings.Contains(ctxText, e.Text) {
					t.Errorf("%s is in the section but not in the context", e.ID)
				}
			}
		}
		// The newest are kept.
		if n > 0 && !strings.Contains(section, ext[len(ext)-1].Text) {
			t.Errorf("the newest entry is left out")
		}
		return n
	}
	src.batch = memoryExtensionBatch{Entries: qaSourceEntries(ext...), Tagged: true}
	for _, choice := range memoryExtensionStandingOptions {
		setSettings(t, s, func(v *Settings) { v.MemoryExtensionStandingBytes = &choice })
		src.batch.StandingBytes = choice
		s.live.standing.Reset("qa-machine", "qa-main")
		if n := carried(t); n != 7 {
			t.Errorf("choice %d: got %d rendered entries", choice, n)
		}
		a, err := s.standingMemory(ctx, "qa-main")
		if err != nil || len(a.Entries) != 8 {
			t.Fatalf("raw standing entries %d: %v", len(a.Entries), err)
		}
	}
}

func TestMemoryStandingPinAndDynamicScope(t *testing.T) {
	s, src := memoryExtensionService(t, true)
	no := false
	rows := []wire.MemoryEntry{
		{ID: "rule", Text: "initial", Standing: true, Domain: "work"},
		{ID: "stance", Text: "verify this", Layer: "stance", Topic: "sampletopic", Domain: "work", SpeakerVerified: &no},
		{ID: "other", Text: "private", Layer: "stance", Topic: "sampletopic", Domain: "life", Standing: true},
	}
	src.batch.Entries = qaSourceEntries(rows...)
	p := ContextParams{MachineID: "qa-machine", SessionID: "qa-plain-1", Query: "sampletopic"}
	read := func() string { return s.Context(t.Context(), p).Text }
	if got := read(); !strings.Contains(got, "initial") || !strings.Contains(got, "verify this") || strings.Contains(got, "private") {
		t.Fatal(got)
	}
	rows[0].Text = "replacement"
	rows[1].Standing = true
	src.batch.Entries = qaSourceEntries(rows...)
	d := s.standingTurnDedup(t.Context(), p.MachineID, p.SessionID, src.batch)
	if !d.Has("", "initial") || d.Has("", "replacement") || d.Has(memoryExtensionIDPrefix+"stance", "") {
		t.Fatal("standalone recall drifted from the standing version")
	}
	if got := read(); !strings.Contains(got, "initial") || strings.Contains(got, "replacement") {
		t.Fatal(got)
	}
	p.RecoveryID = "first"
	p.RecoveryOnly = true
	read()
	p.RecoveryOnly = false
	if got := read(); !strings.Contains(got, "replacement") {
		t.Fatal(got)
	}
	rows[0].Text = "third version"
	src.batch.Entries = qaSourceEntries(rows...)
	if got := read(); strings.Contains(got, "third version") {
		t.Fatal(got)
	}
	p.RecoveryID = "second"
	if got := read(); !strings.Contains(got, "third version") {
		t.Fatal(got)
	}
}

// GET/PUT /api/v1/assistant: 4096 by default; 4096, 8192, 16384 and 32768 saved and read back; anything else refused with 400 and nothing saved; a change names its manager.
func TestMemoryExtensionStandingSettingHTTP(t *testing.T) {
	s := newServiceOn(t, newFakeHub().withMachine(), &memStore{})
	get := func() assistantView {
		t.Helper()
		w, v := permissionSettingsRequest(t, s, http.MethodGet, "/api/v1/assistant", s.managerIdentity(), "full", "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET: %d %s", w.Code, w.Body.String())
		}
		return v
	}
	put := func(body string, want int) assistantView {
		t.Helper()
		w, v := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.managerIdentity(), "full", body)
		if w.Code != want {
			t.Fatalf("PUT %s: %d, want %d: %s", body, w.Code, want, w.Body.String())
		}
		if want == http.StatusBadRequest && !strings.Contains(w.Body.String(), "4096, 8192, 16384 or 32768") {
			t.Errorf("PUT %s: the refusal does not name the choices: %s", body, w.Body.String())
		}
		return v
	}
	if got := get().MemoryExtensionStandingBytes; got != 4096 {
		t.Fatalf("default = %d, want 4096", got)
	}
	for _, body := range []string{
		`{"memory_extension_standing_bytes":0}`, `{"memory_extension_standing_bytes":-4096}`,
		`{"memory_extension_standing_bytes":4095}`, `{"memory_extension_standing_bytes":4097}`,
		`{"memory_extension_standing_bytes":6144}`, `{"memory_extension_standing_bytes":12288}`,
		`{"memory_extension_standing_bytes":24576}`, `{"memory_extension_standing_bytes":32769}`, `{"memory_extension_standing_bytes":8}`,
	} {
		put(body, http.StatusBadRequest)
	}
	// Not a number at all: refused by the decoder.
	for _, body := range []string{`{"memory_extension_standing_bytes":"8192"}`, `{"memory_extension_standing_bytes":"8KB"}`, `{"memory_extension_standing_bytes":8192.5}`} {
		w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.managerIdentity(), "full", body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("PUT %s: %d, want 400", body, w.Code)
		}
	}
	if got := get().MemoryExtensionStandingBytes; got != 4096 {
		t.Fatalf("after refusals = %d, want 4096", got)
	}
	// Without the manager it is for: refused.
	if w := putAssistantSettingsReq(s, `{"memory_extension_standing_bytes":8192}`, false); w.Code != http.StatusBadRequest {
		t.Errorf("PUT without the manager: %d, want 400", w.Code)
	}
	for _, b := range []int{8192, 16384, 32768, 4096} {
		if got := put(fmt.Sprintf(`{"memory_extension_standing_bytes":%d}`, b), http.StatusOK).MemoryExtensionStandingBytes; got != b {
			t.Errorf("PUT %d answered %d", b, got)
		}
		if got := get().MemoryExtensionStandingBytes; got != b {
			t.Errorf("after PUT %d, GET = %d", b, got)
		}
		if got := s.memoryExtensionStandingBytes(context.Background()); got != b {
			t.Errorf("after PUT %d, in effect %d", b, got)
		}
	}
	// Another setting's PUT leaves it alone.
	put(`{"memory_extension_standing_bytes":32768}`, http.StatusOK)
	put(`{"recent_task_chats":true}`, http.StatusOK)
	if got := get().MemoryExtensionStandingBytes; got != 32768 {
		t.Errorf("after another PUT = %d, want 32768", got)
	}
}

// persona_settings: listed with get and set; set takes 4096, 8192, 16384 or 32768 as a JSON number and refuses anything else; an unchanged value is a no-op; a change shows its card and applies.
func TestMemoryExtensionStandingSettingTool(t *testing.T) {
	ctx := context.Background()
	s := newServiceOn(t, newFakeHub().withMachine(), &memStore{})
	var st ownSetting
	for _, o := range s.ownSettings(t.Context()) {
		if o.Key == "assistant.memory_extension_standing_bytes" {
			st = o
		}
	}
	if st.Key == "" || !slices.Contains(st.Actions, "get") || !slices.Contains(st.Actions, "set") {
		t.Fatalf("persona_settings lists %+v", st.Setting)
	}
	if !strings.Contains(st.Value, "4096, 8192, 16384 or 32768") || !strings.Contains(st.About, "bytes") || !strings.Contains(st.About, "4 KB") ||
		!strings.Contains(st.About, "32 KB") {
		t.Errorf("description: about %q, value %q", st.About, st.Value)
	}
	if got, err := st.get(ctx); err != nil || got != "4096" {
		t.Fatalf("get = %q, %v; want 4096", got, err)
	}
	for _, raw := range []string{`0`, `4095`, `5000`, `12288`, `24576`, `32769`, `-1`, `"8192"`, `"8KB"`, `null`, `8192.5`, `true`} {
		if _, err := st.set(ctx, json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), "4096, 8192, 16384 or 32768") {
			t.Errorf("set %s: %v, want refused", raw, err)
		}
	}
	if ch, err := st.set(ctx, json.RawMessage(`4096`)); err != nil || ch == nil || ch.apply != nil {
		t.Fatalf("unchanged set: %+v, %v", ch, err)
	}
	for _, b := range []int{32768, 16384, 8192, 4096} {
		ch, err := st.set(ctx, json.RawMessage(strconv.Itoa(b)))
		if err != nil || ch == nil || ch.apply == nil {
			t.Fatalf("set %d: %+v, %v", b, ch, err)
		}
		if card := ch.cardText(i18n.Default); !strings.Contains(card, strconv.Itoa(b/1024)+" KB") {
			t.Errorf("card for %d = %q", b, card)
		}
		if _, err := ch.apply(ctx); err != nil {
			t.Fatalf("apply %d: %v", b, err)
		}
		if got, _ := st.get(ctx); got != strconv.Itoa(b) {
			t.Errorf("after set %d, get = %s", b, got)
		}
	}
}
