//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAutoTitleUsesContextExcerpts(t *testing.T) {
	first := `<persona-context>
Live snapshot sentinel
<persona-context kind="context" title="Nested snapshot title">Nested snapshot body</persona-context>
</persona-context>
<persona-context kind="snapshot" title="Snapshot title sentinel">Typed snapshot</persona-context>
<persona-context kind="forward" title="Export &amp; billing" author="Example Sender" url="https://example.com/source-link" msg="opaque-message-id">
<persona-context>Nested forward snapshot</persona-context>
The export cache keeps an invoice past its expiry.
</persona-context>
<persona-context kind="context">
Example Reviewer noticed the audit report also uses the stale invoice.

(Mail account_id metadata-account, mailbox INBOX, uid 42; use mail_read)
</persona-context>
<jarvis-context title="Quarterly reconciliation">The reconciliation report subject</jarvis-context>
<persona-context kind="message-source" title="Transport title">Transport metadata</persona-context>
Please take a look.`
	s, f := titleService(t, []string{"研究 | 导出缓存时长"})
	f.setItems(titleTestExchange(first, "I will check the report.")...)
	s.titleNew("server", "conversation", time.Now())
	s.titleAfterTurn(t.Context(), "server", "conversation")

	calls := f.modelCalls()
	if len(calls) != 1 {
		t.Fatalf("title calls = %d, want 1", len(calls))
	}
	input := calls[0].User
	for _, want := range []string{"Export &amp; billing", "Example Sender", "The export cache", "Example Reviewer", "Quarterly reconciliation", "The reconciliation report subject", "Please take a look."} {
		if !strings.Contains(input, want) {
			t.Errorf("missing %q in title input:\n%s", want, input)
		}
	}
	for _, noise := range []string{"Live snapshot sentinel", "Nested snapshot", "Nested forward snapshot", "Snapshot title sentinel",
		"Typed snapshot", "opaque-message-id", "source-link", "metadata-account", "Transport title", "Transport metadata"} {
		if strings.Contains(input, noise) {
			t.Errorf("unexpected %q in title input:\n%s", noise, input)
		}
	}
}

func TestAutoTitleCanNameFromContextAlone(t *testing.T) {
	s, f := titleService(t, []string{"评审 | 导出缓存"})
	f.setItems(titleTestExchange(`<persona-context kind="context" title="Invoice cache">Review the cache lifetime.</persona-context>`, "")...)
	s.titleNew("server", "conversation", time.Now())
	s.titleAfterTurn(t.Context(), "server", "conversation")

	if got := testStoredTitle(s, "conversation"); !strings.HasSuffix(got, " | 评审 | 导出缓存") {
		t.Fatalf("context-only title = %q after %d calls", got, len(f.modelCalls()))
	}
}

func TestAutoTitleIgnoresAutomaticPromptContext(t *testing.T) {
	for _, lang := range []struct{ segment, relay string }{
		{"en", "English"}, {"zh-Hans", "简体中文"}, {"ja", "日本語"},
	} {
		relay := prompts.RenderRelayLater(prompts.RelayLater{
			Language: lang.relay,
			Items:    []prompts.RelayLaterItem{{FromTitle: "Background chat", Text: "A quiet note"}},
		})
		segment := prompts.RenderSegmentHandoff(prompts.SegmentHandoff{Language: lang.segment, Summary: "Earlier work"})
		for _, tc := range []struct{ name, block string }{{"relay", relay}, {"segment", segment}} {
			t.Run(lang.segment+"/"+tc.name, func(t *testing.T) {
				const user = "Please check the invoice."
				const quote = `<persona-context kind="quote" title="Selection" url="https://example.com/quote">Invoice total</persona-context>`
				handoff := prompts.RenderSessionHandoff("The user selected this conversation.", nil)
				raw := tc.block + "\n" + quote + "\n" + handoff + "\n" + user
				input := prepareTitleInput([]titleExchange{{user: raw}}, "").Exchanges[0]
				if len(input.Contexts) != 2 || input.Contexts[0].Title != "Selection" || input.Contexts[0].Excerpt != "Invoice total" ||
					input.Contexts[1].Title != "Previous conversation" || !strings.Contains(input.Contexts[1].Excerpt, "The user selected this conversation.") {
					t.Errorf("title contexts = %+v, want the selection and explicit handoff", input.Contexts)
				}
				if !strings.HasSuffix(input.User, user) {
					t.Errorf("title user text = %q, want it to end in %q", input.User, user)
				}
			})
		}
	}
}

func TestAutoTitleIgnoresClippedAutomaticContextInSavedHistory(t *testing.T) {
	const reply = "I will check the invoice."
	prompt := prompts.RenderSegmentHandoff(prompts.SegmentHandoff{Language: "en", Summary: "Earlier work", Text: "Check the invoice."})
	preview, _, _ := strings.Cut(prompt, "\n\n")
	items := titleTestExchange(preview, reply)
	items[0].Stored = &proto.StoredItem{SourceBytes: len(prompt)}
	s, f := titleService(t, nil)
	f.setItems(items...)

	exchanges, ok := s.titleExchanges(t.Context(), "server", "conversation", 2)
	if !ok || len(exchanges) != 1 || exchanges[0].user != "" || exchanges[0].reply != reply {
		t.Fatalf("saved title exchanges = %+v, read=%v, want only the reply in the first exchange", exchanges, ok)
	}
}

func TestAutoTitleUsesInboxSubjectWithoutToolGuidance(t *testing.T) {
	s, f := titleService(t, []string{"评审 | 发票核对"})
	f.setItems(titleTestExchange(`<persona-context kind="context" title="Inbox matter · Invoice reconciliation">
The user handed this matter to you from the Inbox (event id: opaque-event-id); call inbox_suggest.
- kind reply: a draft for the user.
</persona-context>
Please take a look.`, "")...)
	s.titleNew("server", "conversation", time.Now())
	s.titleAfterTurn(t.Context(), "server", "conversation")
	calls := f.modelCalls()
	if len(calls) != 1 {
		t.Fatalf("title calls = %d, want 1", len(calls))
	}
	if input := calls[0].User; !strings.Contains(input, "Invoice reconciliation") ||
		strings.Contains(input, "inbox_suggest") || strings.Contains(input, "opaque-event-id") {
		t.Fatalf("expected the subject without the tool guidance, got:\n%s", input)
	}
}

func TestAutoTitleBoundsContextAndDialogue(t *testing.T) {
	body := strings.Repeat("海", 350) + "beyond-excerpt"
	first := strings.Repeat(`<persona-context kind="forward" title="Report">`+body+"</persona-context>\n", 12) + strings.Repeat("a", 4000)
	s, f := titleService(t, []string{"研究 | 导出缓存"})
	f.setItems(titleTestExchange(first, strings.Repeat("b", 4000))...)
	s.titleNew("server", "conversation", time.Now())
	s.titleAfterTurn(t.Context(), "server", "conversation")

	calls := f.modelCalls()
	if len(calls) != 1 {
		t.Fatalf("title calls = %d, want 1", len(calls))
	}
	input := calls[0].User
	if !utf8.ValidString(input) || utf8.RuneCountInString(input) > 4000 {
		t.Fatalf("invalid or oversized title input (%d runes)", utf8.RuneCountInString(input))
	}
	if !strings.Contains(input, strings.Repeat("海", 350)) || strings.Contains(input, "beyond-excerpt") || strings.Count(input, "Report") >= 12 {
		t.Fatal("the first excerpt should retain 350 runes and the context list should be bounded")
	}
}

func TestTitleContextBudgetIncludesEscaping(t *testing.T) {
	raw := strings.Repeat(`<persona-context kind="forward" title="Quotation">Source: `+
		strings.Repeat("&", 350)+"</persona-context>\n", 5)
	input := prompts.RenderSessionTitleInput(prepareTitleInput([]titleExchange{{user: raw}}, ""))
	if !strings.Contains(input, "&amp;") || utf8.RuneCountInString(input) > titleContextRunes+180 {
		t.Fatalf("escaped context exceeded its budget: %d runes", utf8.RuneCountInString(input))
	}
}

func TestAutoTitleRefinesOnceAfterAnEarlyExchange(t *testing.T) {
	for _, tc := range []struct {
		name, first, initial string
	}{
		{"thin request", "Please review this before release.", "评审 | 发版清单"},
		{"generic title", "请核对开具发票后导出文件里的有效期", "评审 | 上线前 MR 只读 CR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const refined = "评审 | 发票导出有效期"
			s, f := titleService(t, []string{tc.initial, refined, "功能 | 另一个主题"})
			first := titleTestExchange(tc.first, "I asked someone to look.")
			f.setItems(first...)
			s.titleNew("server", "conversation", time.Now())
			s.titleAfterTurn(t.Context(), "server", "conversation")
			s.titleAfterTurn(t.Context(), "server", "conversation") // a duplicate notification for the first turn
			if got := len(f.modelCalls()); got != 1 {
				t.Fatalf("first turn used %d model calls, want 1", got)
			}

			second := append(first, titleTestExchange("Any findings?", "The invoice export keeps expired invoices.")...)
			f.setItems(second...)
			s.titleAfterTurn(t.Context(), "server", "conversation")
			calls := f.modelCalls()
			if len(calls) != 2 || !strings.Contains(calls[1].User, tc.first) || !strings.Contains(calls[1].User, "The invoice export keeps expired invoices.") {
				t.Fatalf("refinement should read both exchanges: %+v", calls)
			}

			f.setItems(append(second, titleTestExchange("Discuss an unrelated feature.", "The new feature...")...)...)
			s.titleAfterTurn(t.Context(), "server", "conversation")
			if got := testStoredTitle(s, "conversation"); !strings.HasSuffix(got, " | "+refined) || len(f.modelCalls()) != 2 {
				t.Fatalf("refinement ran more than once or failed: %q after %d calls", got, len(f.modelCalls()))
			}
		})
	}
}

func TestAutoTitleCanWaitForThirdTurn(t *testing.T) {
	s, f := titleService(t, []string{"探索 | 查看问题", "修复 | 发票导出有效期"})
	first := titleTestExchange("Please check this.", "Looking into it.")
	f.setItems(first...)
	s.titleNew("server", "conversation", time.Now())
	s.titleAfterTurn(t.Context(), "server", "conversation")

	second := append(first, titleTestExchange("Continue.", "Still looking.")...)
	f.setItems(second...)
	s.titleAfterTurn(t.Context(), "server", "conversation")
	if got := len(f.modelCalls()); got != 1 {
		t.Fatalf("generic follow-up should leave the attempt for turn three, got %d calls", got)
	}

	f.setItems(append(second, titleTestExchange("The invoice export keeps expired invoices.", "The cache is populated before validation.")...)...)
	s.titleAfterTurn(t.Context(), "server", "conversation")
	if got := testStoredTitle(s, "conversation"); !strings.HasSuffix(got, " | 修复 | 发票导出有效期") || len(f.modelCalls()) != 2 {
		t.Fatalf("third turn should add the missing detail: %q after %d calls", got, len(f.modelCalls()))
	}
}

func TestAutoTitleRefinesFromPagedHistoryAfterTheTurnCloses(t *testing.T) {
	s, f := titleService(t, []string{"探索 | 查看问题", "修复 | 发票导出有效期"})
	f.itemsPage = 3
	first := []proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, Text: "Please check this."},
		{Seq: 2, Role: "user", Kind: proto.KindText, Queued: true, Text: "Queued aside about workspaces"},
		{Seq: 3, Role: "assistant", Kind: proto.KindText, Text: "Looking into it."},
	}
	f.setItems(first...)
	s.titleNew("server", "conversation", time.Now())
	s.titleAfterTurn(t.Context(), "server", "conversation")

	second := append(first,
		proto.Item{Seq: 4, Role: "user", Kind: proto.KindText, Text: "The invoice export keeps expired invoices."},
		proto.Item{Seq: 5, Role: "assistant", Kind: proto.KindText, Narration: true, Text: "Interim narration"})
	f.setItems(second...)
	s.titleAfterTurn(t.Context(), "server", "conversation")
	if got := len(f.modelCalls()); got != 1 {
		t.Fatalf("the open second turn used the refinement: %d model calls", got)
	}

	f.setItems(append(second, proto.Item{Seq: 6, Kind: "turn_duration"})...)
	s.titleAfterTurn(t.Context(), "server", "conversation")
	calls := f.modelCalls()
	if len(calls) != 2 || !strings.Contains(calls[1].User, "The invoice export") ||
		strings.Contains(calls[1].User, "Queued aside") || strings.Contains(calls[1].User, "Interim narration") {
		t.Fatalf("refinement should read both completed prompts: %+v", calls)
	}
}

func TestAutoTitleSkipsAfterTheEarlyWindow(t *testing.T) {
	s, f := titleService(t, []string{"探索 | 查看问题", "修复 | 发票导出有效期"})
	first := titleTestExchange("Please check this.", "Looking into it.")
	f.setItems(first...)
	s.titleNew("server", "conversation", time.Now())
	s.titleAfterTurn(t.Context(), "server", "conversation")

	late := append(first, titleTestExchange("Continue.", "Still looking.")...)
	late = append(late, titleTestExchange("Anything yet?", "Still looking.")...)
	late = append(late, titleTestExchange("The invoice export keeps expired invoices.", "The cache is populated before validation.")...)
	f.setItems(late...)
	s.titleAfterTurn(t.Context(), "server", "conversation")
	if got := len(f.modelCalls()); got != 1 {
		t.Fatalf("fourth turn used the early refinement, got %d calls", got)
	}
}

func TestAutoTitleKeepsSpecificFirstTitle(t *testing.T) {
	for _, first := range []string{"Check SSH", `<persona-context kind="forward" title="SSH key expiry">Check the rotation grace period.</persona-context>
Can you check this?`} {
		s, f := titleService(t, []string{"修复 | SSH密钥过期", "修复 | 发票导出有效期"})
		opening := titleTestExchange(first, "I asked someone to look.")
		f.setItems(opening...)
		s.titleNew("server", "conversation", time.Now())
		s.titleAfterTurn(t.Context(), "server", "conversation")
		f.setItems(append(opening, titleTestExchange("The invoice export keeps expired invoices.", "The cache is populated before validation.")...)...)
		s.titleAfterTurn(t.Context(), "server", "conversation")
		if got := testStoredTitle(s, "conversation"); !strings.HasSuffix(got, " | 修复 | SSH密钥过期") || len(f.modelCalls()) != 1 {
			t.Fatalf("specific first title changed: %q after %d calls for %q", got, len(f.modelCalls()), first)
		}
	}
}

func TestAutoTitleRefinementFailureConsumesTheAttempt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply string
		down  bool
	}{
		{"generic result", "评审 | MR", false},
		{"invalid result", "Invalid format", false},
		{"temporary failure", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := titleService(t, []string{"评审 | 发版清单", tc.reply})
			first := titleTestExchange("Please check this.", "Looking into it.")
			f.setItems(first...)
			s.titleNew("server", "conversation", time.Now())
			s.titleAfterTurn(t.Context(), "server", "conversation")
			saved := testStoredTitle(s, "conversation")

			// A new manager reads the opportunity from the existing title book.
			s = withSettings(t, f, New(Options{Hub: f, Store: s.store, Logf: testLogf(t)}))
			f.mu.Lock()
			f.modelDown = tc.down
			f.mu.Unlock()
			second := append(first, titleTestExchange("The invoice export keeps expired invoices.", "The cache is populated before validation.")...)
			f.setItems(second...)
			s.titleAfterTurn(t.Context(), "server", "conversation")

			s = withSettings(t, f, New(Options{Hub: f, Store: s.store, Logf: testLogf(t)}))
			f.mu.Lock()
			f.modelDown = false
			f.replies = append(f.replies, "修复 | 发票导出有效期")
			f.mu.Unlock()
			f.setItems(append(second, titleTestExchange("Expiry timestamps come back in UTC.", "The parser assumes local time.")...)...)
			s.titleAfterTurn(t.Context(), "server", "conversation")
			if got := testStoredTitle(s, "conversation"); got != saved || len(f.modelCalls()) != 2 {
				t.Fatalf("failure should keep %q with no retry, got %q after %d calls", saved, got, len(f.modelCalls()))
			}
		})
	}
}

func TestAutoTitleKeepsManualNames(t *testing.T) {
	for _, method := range []string{"app", "user_asked", "assistant"} {
		t.Run(method, func(t *testing.T) {
			s, f := titleService(t, []string{"探索 | 查看问题", "修复 | 发票导出有效期"})
			setSettings(t, s, func(cfg *Settings) { cfg.MachineID = "server" })
			f.setSessions("server", proto.Session{SessionID: "conversation", Assistant: true, Agent: "codex"})
			first := titleTestExchange("Please check this.", "Looking into it.")
			f.setItems(first...)
			s.titleNew("server", "conversation", time.Now())
			s.titleAfterTurn(t.Context(), "server", "conversation")

			wantBy := titleByUser
			if method == "app" {
				if _, err := s.Rename(t.Context(), RenameParams{MachineID: "server", SessionID: "conversation", Params: map[string]any{"title": "Chosen name"}}); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := runJSON(t, s, "conversation", "conversation_rename", map[string]any{
					"id": "conversation", "kind": "修复", "topic": "Chosen name", "user_asked": method == "user_asked",
				}); err != nil {
					t.Fatal(err)
				}
				if method == "assistant" {
					wantBy = titleByAssistant
				}
			}
			f.setItems(append(first, titleTestExchange("The invoice export keeps expired invoices.", "The cache is populated before validation.")...)...)
			s.titleAfterTurn(t.Context(), "server", "conversation")
			got := testStoredTitle(s, "conversation")
			by, _ := s.titleOf("conversation")
			if !strings.HasSuffix(got, "Chosen name") || by != wantBy || len(f.modelCalls()) != 1 {
				t.Fatalf("manual title = %q by %q after %d model calls", got, by, len(f.modelCalls()))
			}
		})
	}
}

func TestAutoTitleConcurrentTurnEndAndRename(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block int32
		want  string
	}{
		{"second turn ends during initial naming", 1, "修复 | 发票导出有效期"},
		{"user renames during refinement", 2, "Chosen name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.setSessions("server", proto.Session{SessionID: "conversation", Assistant: true, Agent: "codex"})
			var calls atomic.Int32
			entered, release := make(chan struct{}), make(chan struct{})
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				n := calls.Add(1)
				if n == tc.block {
					close(entered)
					select {
					case <-release:
					case <-req.Context().Done():
						return
					}
				}
				reply := "探索 | 查看问题"
				if n > 1 {
					reply = "修复 | 发票导出有效期"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"content": []map[string]string{{"type": "text", "text": reply}}, "stop_reason": "end_turn",
				})
			}))
			t.Cleanup(model.Close)
			open := sync.OnceFunc(func() { close(release) })
			defer open()
			f.hello.Models.AI = ai.Config{BaseURL: model.URL, APIKey: "test-key", Model: "title-model"}
			s := newTestService(t, f)
			first := titleTestExchange("Please check this.", "Looking into it.")
			second := append(first, titleTestExchange("The invoice export keeps expired invoices.", "The cache is populated before validation.")...)
			f.setItems(first...)
			s.titleNew("server", "conversation", time.Now())
			if tc.block == 2 {
				s.titleAfterTurn(t.Context(), "server", "conversation")
				f.setItems(second...)
			}

			finished := make(chan struct{})
			go func() {
				s.titleAfterTurn(t.Context(), "server", "conversation")
				close(finished)
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("the gated title call did not start")
			}
			if tc.block == 1 {
				f.setItems(second...)
				s.titleAfterTurn(t.Context(), "server", "conversation")
			} else if _, err := s.Rename(t.Context(), RenameParams{MachineID: "server", SessionID: "conversation",
				Params: map[string]any{"title": tc.want}}); err != nil {
				t.Fatal(err)
			}
			open()
			select {
			case <-finished:
			case <-time.After(5 * time.Second):
				t.Fatal("the title request did not finish")
			}
			if got := testStoredTitle(s, "conversation"); !strings.HasSuffix(got, tc.want) || calls.Load() != 2 {
				t.Fatalf("title = %q, want suffix %q after 2 calls, got %d", got, tc.want, calls.Load())
			}
		})
	}
}

func TestAutoTitleRedundantKindWords(t *testing.T) {
	for _, tc := range []struct{ response, want string }{
		{"评审 | 权限缓存 CR", "评审 | 权限缓存"},
		{"修复 | 修复搜索框重叠", "修复 | 搜索框重叠"},
		{"研究 | 调研竞品定价", "研究 | 竞品定价"},
		{"评审 | Review export cache", "评审 | export cache"},
		{"评审 | CRLF normalization", "评审 | CRLF normalization"},
		{"修复 | 不修复时的提示文案", "修复 | 不修复时的提示文案"},
		{"研究 | 研究院预算", "研究 | 研究院预算"},
	} {
		t.Run(tc.response, func(t *testing.T) {
			s, f := titleService(t, []string{tc.response})
			f.hello.Locale = "en"
			f.setItems(titleTestExchange("Check the export cache", "The time limit excludes the latest invoice.")...)
			s.titleNew("server", "conversation", time.Now())
			s.titleAfterTurn(t.Context(), "server", "conversation")
			if got := testStoredTitle(s, "conversation"); !strings.HasSuffix(got, " | "+tc.want) {
				t.Fatalf("title = %q, want suffix %q", got, tc.want)
			}
		})
	}
}

func TestSessionTitlePromptSpecificityContract(t *testing.T) {
	for _, language := range []string{"", "English", "日本語"} {
		system := prompts.RenderSessionTitle(prompts.SessionTitle{Language: language, TopicMax: 20})
		for _, want := range []string{
			"「类型 | 主题」", strings.Join(titleKinds, " / "), "主题不重复类型的同义词", "「CR」", "「调研」",
			"「查看问题」", "功能、模块、对象、人名", "评审 | 发票导出权限", "修复 | 搜索框和顶栏重叠", "研究 | 竞品订阅定价",
		} {
			if !strings.Contains(system, want) {
				t.Errorf("%q prompt missing %q", language, want)
			}
		}
	}
}

func TestGoldenSessionTitleRefinement(t *testing.T) {
	for _, locale := range []string{"zh-Hans", "en", "ja"} {
		t.Run(locale, func(t *testing.T) {
			s, f := titleService(t, []string{"修复 | 发票导出有效期"})
			f.hello.Locale = locale
			first := titleExchange{user: `<persona-context>
Omit this live snapshot.
</persona-context>
<persona-context kind="forward" title="Invoice &amp; exports" author="Example sender">
The billing export contained an old invoice.
</persona-context>
Please check this.`, reply: "I have asked someone to look."}
			second := titleExchange{user: "What did they find?", reply: "The export cache keeps expired invoices."}
			s.makeTitle(t.Context(), time.Now(), prepareTitleInput([]titleExchange{first, second}, ""))
			calls := f.modelCalls()
			if len(calls) != 1 {
				t.Fatalf("title calls = %d, want 1", len(calls))
			}
			golden(t, "session_title.refinement."+locale, calls[0].User)
		})
	}
}

func titleTestExchange(user, assistant string) []proto.Item {
	return []proto.Item{
		{Role: "user", Kind: proto.KindText, Text: user},
		{Role: "assistant", Kind: proto.KindText, Text: assistant},
	}
}

func testStoredTitle(s *Service, id string) string {
	titles, _ := s.conversationTitles()
	return titles[id].title
}
