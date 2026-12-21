//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/inboxtranslate"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// passOver waits for the translation pass to end.
func (h *inboxHub) passOver() {
	h.Service.inbox.translating.Lock()
	h.Service.inbox.translating.Unlock()
}

// translateModelAs gives the translation model another model name (on the same server): another fingerprint.
func (h *inboxHub) translateModelAs(t *testing.T, name string) string {
	t.Helper()
	h.in.mu.Lock()
	c := h.in.models[models.PurposeTranslate].Config()
	c.Model = name
	h.in.models[models.PurposeTranslate] = ai.New(c)
	h.in.mu.Unlock()
	fp, err := h.Service.inboxtranslate().Fingerprint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

func TestNewMailIsTranslatedBeforeItIsOpened(t *testing.T) {
	h, en, zh, translated := translateHub(t)
	ctx := context.Background()
	fp1, _ := h.Service.inboxtranslate().Fingerprint(ctx)
	h.Service.translateInbox(ctx)
	h.passOver()
	tr := en.Translations["zh-Hans"]
	if tr == nil || tr.Subject != "设计评审能改期吗？" || tr.Of != "7" || tr.ModelFingerprint != fp1 {
		t.Fatalf("not translated: %+v", tr)
	}
	if zh.Translations != nil || translated() != 1 {
		t.Fatalf("Chinese mail translated into Chinese (%d asked)", translated())
	}
	// The list carries subject and preview, not the body.
	h.Service.inbox.mu.Lock()
	listed := en.listed()
	h.Service.inbox.mu.Unlock()
	if l := listed.Translations["zh-Hans"]; l == nil || l.Subject == "" || l.Text != "" {
		t.Fatalf("listed: %+v", l)
	}
	raw, _ := json.Marshal(listed)
	if !json.Valid(raw) {
		t.Fatal("bad json")
	}
	// Opening the mail (POST /api/v1/translate/mail) finds the stored translation, by the same model only.
	h.Service.inboxtranslate().ForgetCachedTranslations() // not from the cache: from the item
	ref := assistantwire.InboxMailRef{AccountID: "a", UID: 7, Mailbox: "INBOX"}
	if got, err := h.Service.inboxtranslate().Mail(ctx, ref, "zh-Hans"); err != nil || got.Subject != "设计评审能改期吗？" || got.ModelFingerprint != fp1 || translated() != 1 {
		t.Fatalf("opened: %+v %v (%d asked)", got, err, translated())
	}
	fp2 := h.translateModelAs(t, "m2")
	if got, err := h.Service.inboxtranslate().Mail(ctx, ref, "zh-Hans"); err != nil || got.ModelFingerprint != fp2 || translated() != 2 {
		t.Fatalf("another model's translation was taken: %+v %v", got, err)
	}
	// Translated already: the next pass asks nothing; another model: translated again.
	h.Service.translateInbox(ctx)
	h.passOver()
	if translated() != 2 {
		t.Fatalf("translated again: %d", translated())
	}
	h.translateModelAs(t, "m3")
	h.Service.translateInbox(ctx)
	h.passOver()
	if translated() != 3 {
		t.Fatalf("not translated for the new model: %d", translated())
	}
	// No device wants it: nothing to do.
	h.setConfig(func(c *assistantwire.InboxConfig) { c.Translate = nil })
	en.Translations = nil
	h.Service.translateInbox(ctx)
	h.passOver()
	if translated() != 3 {
		t.Fatal("translated with no target")
	}
}

// Short texts keep their order and are cached by the model that translated them: a changed model is asked again.
func TestTranslateTextsKeepsOrderAndCaches(t *testing.T) {
	h := newInboxHub(t)
	ctx := context.Background()
	// One server answering reply; the model's name is the fingerprint's part a test changes ("": no model).
	var reply atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": reply.Load()}}})
	}))
	t.Cleanup(srv.Close)
	set := func(answer, name string) {
		reply.Store(answer)
		h.in.mu.Lock()
		h.in.models[models.PurposeTranslate] = nil
		if name != "" {
			h.in.models[models.PurposeTranslate] = ai.New(ai.Config{BaseURL: srv.URL, APIKey: "k", Model: name})
		}
		h.in.mu.Unlock()
	}
	set(`{"texts":["你好","明天见"]}`, "fp1")
	out, err := h.Service.inboxtranslate().Texts(ctx, []string{"Hello", "", "See you tomorrow"}, "zh-Hans")
	if err != nil || strings.Join(out, "|") != "你好||明天见" {
		t.Fatalf("%q %v", out, err)
	}
	// Cached now: a model that would answer wrongly is not asked.
	set(`{"texts":["错"]}`, "fp1")
	if out, err := h.Service.inboxtranslate().Texts(ctx, []string{"See you tomorrow"}, "zh-Hans"); err != nil || out[0] != "明天见" {
		t.Fatalf("%q %v", out, err)
	}
	// Another model: asked again.
	set(`{"texts":["新模型"]}`, "fp2")
	if out, err := h.Service.inboxtranslate().Texts(ctx, []string{"See you tomorrow"}, "zh-Hans"); err != nil || out[0] != "新模型" {
		t.Fatalf("stale cache: %q %v", out, err)
	}
	if _, err := h.Service.inboxtranslate().Texts(ctx, []string{"x"}, "klingon"); err == nil {
		t.Fatal("unknown language accepted")
	}
	// A count that does not line up is an error, not a shifted list.
	set(`{"texts":["一"]}`, "fp2")
	if _, err := h.Service.inboxtranslate().Texts(ctx, []string{"one", "two"}, "zh-Hans"); err == nil {
		t.Fatal("misaligned answer accepted")
	}
	// No translation model: an error, nothing asked.
	set(`{"texts":["一"]}`, "")
	if _, err := h.Service.inboxtranslate().Texts(ctx, []string{"three"}, "zh-Hans"); err == nil {
		t.Fatal("translated without a model")
	}
}

// The translation's routes are the manager's (relayed by the hub): texts in batches, a mail by reference.
func TestTranslateRoutes(t *testing.T) {
	h, _, _, _ := translateHub(t)
	if code, _ := inboxCall(t, h.routes(), "POST", "/api/v1/translate", `{"texts":[],"target":"zh-Hans"}`); code != http.StatusBadRequest {
		t.Fatalf("no texts: %d", code)
	}
	h.in.mu.Lock()
	h.in.models[models.PurposeTranslate] = fakeModel(t, `{"texts":["你好"]}`)
	h.in.mu.Unlock()
	if code, out := inboxCall(t, h.routes(), "POST", "/api/v1/translate", `{"texts":["Hello"],"target":"zh-Hans"}`); code != http.StatusOK ||
		fmt.Sprint(out["texts"]) != "[你好]" {
		t.Fatalf("texts: %d %v", code, out)
	}
	if code, _ := inboxCall(t, h.routes(), "POST", "/api/v1/translate/mail", `{"uid":7,"target":"zh-Hans"}`); code != http.StatusBadRequest {
		t.Fatalf("a mail without its account: %d", code)
	}
	h.in.mu.Lock()
	h.in.models[models.PurposeTranslate] = fakeModel(t, `{"subject":"设计评审能改期吗？","text":"你好"}`)
	h.in.mu.Unlock()
	if code, out := inboxCall(t, h.routes(), "POST", "/api/v1/translate/mail", `{"account_id":"a","uid":7,"target":"zh-Hans"}`); code != http.StatusOK ||
		out["subject"] != "设计评审能改期吗？" || out["model_fingerprint"] != mustFingerprint(t, h) {
		t.Fatalf("a mail: %d %v", code, out)
	}
	if code, _ := inboxCall(t, h.routes(), "POST", "/api/v1/translate/mail", `{"account_id":"a","uid":99,"target":"zh-Hans"}`); code != http.StatusBadGateway {
		t.Fatalf("a mail the hub can't read: %d", code)
	}
	// The hub reads the mail as readable text (an HTML mail's paragraphs and links kept).
	h.in.mu.Lock()
	asked := slices.Clone(h.in.asked)
	h.in.mu.Unlock()
	readable := false
	for _, p := range asked {
		var ref assistantwire.InboxMailRef
		if p.Method == assistantwire.InboxMailBody && json.Unmarshal(p.Params, &ref) == nil && ref.UID == 7 {
			readable = ref.Readable
		}
	}
	if !readable {
		t.Fatal("the mail was not read as readable text")
	}
}

func TestGoldenTranslateTexts(t *testing.T) {
	h := newInboxHub(t)
	model, calls := captureModel(t, `{"texts":["你好","明天见"]}`)
	h.in.mu.Lock()
	h.in.models[models.PurposeTranslate] = model
	h.in.mu.Unlock()
	if _, err := h.Service.inboxtranslate().Texts(context.Background(), []string{"Hello", "", "See you tomorrow"}, "zh-Hans"); err != nil {
		t.Fatal(err)
	}
	goldenCall(t, "translate_texts", onlyCall(t, calls()))
}

func TestGoldenTranslateMail(t *testing.T) {
	h := newInboxHub(t)
	model, calls := captureModel(t, `{"subject":"季度汇报","text":"请在周五前提交。"}`)
	h.in.mu.Lock()
	h.in.models[models.PurposeTranslate] = model
	h.in.mail = &fakeMail{bodies: map[uint32]assistantwire.InboxMailMessage{7: {Subject: "Quarterly report", Text: "  Please submit it by Friday.  "}}}
	h.in.mu.Unlock()
	if _, err := h.Service.inboxtranslate().Mail(context.Background(), assistantwire.InboxMailRef{AccountID: "acc1", UID: 7, Mailbox: "INBOX"}, "zh-Hans"); err != nil {
		t.Fatal(err)
	}
	goldenCall(t, "translate_mail", onlyCall(t, calls()))
}

func TestTranslationPassOutlivesTheRefreshRequest(t *testing.T) {
	h, en, _, _ := translateHub(t)
	// The refresh request has already answered by the time the pass runs.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h.Service.translateInbox(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.Service.inbox.mu.Lock()
		done := en.Translations["zh-Hans"] != nil
		h.Service.inbox.mu.Unlock()
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.passOver()
	if tr := en.Translations["zh-Hans"]; tr == nil || tr.Subject != "设计评审能改期吗？" {
		t.Fatalf("pass stopped with the request: %+v", tr)
	}
}

// mustFingerprint is the translation model's fingerprint now.
func mustFingerprint(t *testing.T, h *inboxHub) string {
	t.Helper()
	fp, err := h.Service.inboxtranslate().Fingerprint(context.Background())
	if err != nil || fp == "" {
		t.Fatalf("fingerprint %q: %v", fp, err)
	}
	return fp
}

// failingMailHub is the test hub's app calls (appCall), except that reading a mail fails with err.
type failingMailHub struct {
	Hub Hub
	err error
}

func (h *failingMailHub) appCall(ctx context.Context, p AppCall) (json.RawMessage, error) {
	if p.AppID == AppInbox && p.Method == assistantwire.InboxMailBody {
		return nil, h.err
	}
	return h.Hub.AppCall(ctx, p)
}

// An unknown account keeps its code and status, wrapped or not, and is named in the request's language without
// asking the model; any other failure to read the mail stays 502 internal.
func TestTranslateMailUnknownAccount(t *testing.T) {
	h, _, _, translated := translateHub(t)
	bridge := &failingMailHub{Hub: h.Service.hub}
	setHub(h.Service, &hubOver{Hub: bridge.Hub, appCall: bridge.appCall})
	const req = `{"account_id":"none","uid":1,"target":"zh-Hans"}`
	unknown := unknownMailAccount("none") // the mail module's error for an account no longer connected
	for _, err := range []error{unknown, fmt.Errorf("read mail: %w", unknown)} {
		bridge.err = err
		status, body := serveJSON(t, h.Service, "POST", "/api/v1/translate/mail", "ja", req)
		if status != http.StatusNotFound || body["code"] != "mail_account_unknown" || body["error"] != unknown.Text(i18n.Ja) || body["detail"] != nil {
			t.Fatalf("%v: %d %v; want 404 mail_account_unknown in Japanese", err, status, body)
		}
	}
	if translated() != 0 {
		t.Fatalf("unknown account called the translation model %d times", translated())
	}
	bridge.err = errors.New("mail backend unavailable")
	status, body := serveJSON(t, h.Service, "POST", "/api/v1/translate/mail", "en", req)
	if status != http.StatusBadGateway || body["code"] != "internal" || body["error"] != i18n.T(i18n.En, "rpc-errors.failed") || body["detail"] != bridge.err.Error() {
		t.Fatalf("other failure: %d %v", status, body)
	}
}

func TestGoldenTranslationLanguage(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans", "ja"} {
		t.Run(locale, func(t *testing.T) {
			h := newInboxHub(t)
			h.f.hello.Locale = locale
			model, calls := captureModel(t, `{"texts":["Bonjour"],"subject":"Avis","text":"Le 5 juin."}`)
			h.in.mu.Lock()
			h.in.models[models.PurposeTranslate] = model
			h.in.mail = &fakeMail{bodies: map[uint32]assistantwire.InboxMailMessage{7: {Subject: "Notice <X>", Text: "June 5."}}}
			h.in.mu.Unlock()
			ctx := context.Background()
			texts, err := h.Service.inboxtranslate().Texts(ctx, []string{"Hello <X>"}, "fr")
			if err != nil || len(texts) != 1 || texts[0] != "Bonjour" {
				t.Fatalf("batch: %q, %v", texts, err)
			}
			ref := assistantwire.InboxMailRef{AccountID: "acc1", UID: 7, Mailbox: "INBOX"}
			mail, err := h.Service.inboxtranslate().Mail(ctx, ref, "fr")
			if err != nil || mail.Subject != "Avis" || mail.Text != "Le 5 juin." {
				t.Fatalf("mail: %+v, %v", mail, err)
			}
			got := calls()
			if len(got) != 2 {
				t.Fatalf("model calls: %d", len(got))
			}
			goldenCall(t, "translate_texts."+locale, got[0])
			goldenCall(t, "translate_mail."+locale, got[1])
		})
	}
}

// unknownMailAccount stands for the mail module's UnknownAccountError: the core reaches it only through its code,
// status and localized text.
type unknownMailAccount string

func (u unknownMailAccount) Error() string { return u.Text(i18n.En) }
func (u unknownMailAccount) Text(l i18n.Lang) string {
	return i18n.T(l, "mail-errors.account_unknown", i18n.Args{"account": string(u)})
}
func (unknownMailAccount) Code() string    { return "mail_account_unknown" }
func (unknownMailAccount) HTTPStatus() int { return http.StatusNotFound }

// streamModel is a translation model on the Messages API that streams its answer: for every <seg> it was sent, the
// segment again with translate's text, in pieces of a few characters, each flushed on its own.
type streamModel struct {
	translate func(id, text string) string // nil: upper-case everything but the marks
	omit      map[string]bool              // segments it leaves out
	piece     int                          // characters per delta (default 3)
	gate      chan struct{}                // non-nil: after the first piece of a translation, wait for it to close
	cutAfter  int                          // > 0: the connection drops after this many segments
	busy      atomic.Int32                 // answers busy (503) this many more times first
	whole     bool                         // answer one JSON message, not a stream (a server that ignores "stream")
	effort    string                       // the connection's configured reasoning effort ("" for none)
	bodies    []map[string]any             // every request as it was sent
	calls     atomic.Int32
	mu        sync.Mutex
	inputs    []string
	cancelled chan struct{} // closed when a request's context ends before its answer is written
	once      sync.Once
}

var segInput = regexp.MustCompile(`(?s)<seg id="(\d+)">(.*?)</seg>`)
var segMarkInOut = regexp.MustCompile(`⟦(\d{1,4})⟧`)

// upperOutsideMarks is a stand-in translation that changes every letter but keeps the marks: whatever comes back
// unchanged never went through it.
func upperOutsideMarks(_, text string) string {
	parts := segMarkInOut.Split(text, -1)
	marks := segMarkInOut.FindAllString(text, -1)
	var b strings.Builder
	for i, p := range parts {
		b.WriteString(strings.ToUpper(p))
		if i < len(marks) {
			b.WriteString(marks[i])
		}
	}
	return b.String()
}

func (m *streamModel) serve(t *testing.T, h *inboxHub) {
	t.Helper()
	m.cancelled = make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.calls.Add(1)
		if m.busy.Add(-1) >= 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(translateBusyAnswer))
			return
		}
		var in struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		raw, _ := io.ReadAll(r.Body) // read to its end: the server then notices a client that goes away
		if json.Unmarshal(raw, &in) != nil || len(in.Messages) == 0 {
			http.NotFound(w, r) // not this test's client (a node's port probe)
			return
		}
		input := in.Messages[0].Content
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		m.mu.Lock()
		m.inputs = append(m.inputs, input)
		m.bodies = append(m.bodies, body)
		m.mu.Unlock()
		m.mu.Lock()
		translate, omit, cutAfter := m.translate, m.omit, m.cutAfter
		m.mu.Unlock()
		if translate == nil {
			translate = upperOutsideMarks
		}
		var answer []string
		for _, seg := range segInput.FindAllStringSubmatch(input, -1) {
			if !omit[seg[1]] {
				answer = append(answer, fmt.Sprintf(`<seg id="%s">`, seg[1]), translate(seg[1], seg[2]), "</seg>\n")
			}
		}
		if m.whole {
			_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": strings.Join(answer, "")}}, "stop_reason": "end_turn"})
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		flush := func(event, data string) bool {
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
				return false
			}
			w.(http.Flusher).Flush()
			return r.Context().Err() == nil
		}
		flush("message_start", `{"type":"message_start","message":{"model":"m","usage":{"input_tokens":1,"output_tokens":1}}}`)
		flush("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		size := max(m.piece, 3)
		first, segments := true, 0
		for i := 0; i < len(answer); i++ {
			inside := i%3 == 1 // the translation between a segment's tags
			runes := []rune(answer[i])
			for k := 0; k < len(runes); k += size {
				text, _ := json.Marshal(string(runes[k:min(k+size, len(runes))]))
				if !flush("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":`+string(text)+`}}`) {
					m.once.Do(func() { close(m.cancelled) })
					return
				}
				if first && inside && m.gate != nil {
					first = false
					select {
					case <-m.gate:
					case <-r.Context().Done():
						m.once.Do(func() { close(m.cancelled) })
						return
					}
				}
			}
			if answer[i] == "</seg>\n" {
				segments++
				if cutAfter > 0 && segments == cutAfter {
					panic(http.ErrAbortHandler) // the connection drops mid-answer
				}
			}
		}
		flush("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`)
		flush("message_stop", `{"type":"message_stop"}`)
	}))
	t.Cleanup(srv.Close)
	h.in.mu.Lock()
	model := modelAt(t, srv.URL)
	if m.effort != "" {
		c := model.Config()
		c.ReasoningEffort = m.effort
		model = ai.New(c)
	}
	h.in.models[models.PurposeTranslate] = model
	h.in.mu.Unlock()
}

// set changes the model's behaviour between requests.
func (m *streamModel) set(change func(m *streamModel)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(m)
}

func (m *streamModel) input(i int) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i >= len(m.inputs) {
		return ""
	}
	return m.inputs[i]
}

// translatePost sends POST /api/v1/translate/message as a device in a language.
func translatePost(t *testing.T, s *Service, lang, device string, body any) (int, inboxtranslate.ReplyPoll, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	header := map[string][]string{}
	if lang != "" {
		header["Accept-Language"] = []string{lang}
	}
	if device != "" {
		header[assistantwire.DeviceIDHeader] = []string{device}
	}
	res, err := serveHTTP(context.Background(), s, assistantwire.HTTPRequest{Method: "POST", Path: "/api/v1/translate/message", Header: header, Body: raw}, s.lang)
	if err != nil {
		t.Fatal(err)
	}
	var poll inboxtranslate.ReplyPoll
	var plain map[string]any
	_ = json.Unmarshal(res.Body, &poll)
	_ = json.Unmarshal(res.Body, &plain)
	return res.Status, poll, plain
}

// translation is a client's view of one translation: the blocks and what came for each.
type translation struct {
	id     string
	next   int
	start  *inboxtranslate.ReplyEvent
	text   map[string]string // what the deltas said, then the end's text
	ended  map[string]bool
	kept   map[string]bool
	events []inboxtranslate.ReplyEvent
	last   string // done or error
	err    inboxtranslate.ReplyEvent
}

func (tr *translation) take(p inboxtranslate.ReplyPoll) {
	tr.id, tr.next = p.ID, p.Next
	for _, ev := range p.Events {
		tr.events = append(tr.events, ev)
		switch ev.Type {
		case "start":
			e := ev
			tr.start = &e
		case "delta":
			if tr.ended[ev.ID] {
				panic("a delta after its block ended")
			}
			tr.text[ev.ID] += ev.Text
		case "end":
			tr.ended[ev.ID] = true
			tr.kept[ev.ID] = ev.Kept
			tr.text[ev.ID] = ev.Text
		case "done":
			tr.last = "done"
		case "error":
			tr.last, tr.err = "error", ev
		}
	}
}

// translateAll starts a translation and polls it to its end, as a client does.
func translateAll(t *testing.T, s *Service, text, target string) *translation {
	t.Helper()
	tr := &translation{text: map[string]string{}, ended: map[string]bool{}, kept: map[string]bool{}}
	status, p, body := translatePost(t, s, "en", "", map[string]any{"text": text, "target": target, "stream": true})
	if status != http.StatusOK {
		t.Fatalf("start: %d %v", status, body)
	}
	tr.take(p)
	for deadline := time.Now().Add(10 * time.Second); tr.last == ""; {
		if time.Now().After(deadline) {
			t.Fatalf("no end; events %+v", tr.events)
		}
		status, p, body = translatePost(t, s, "en", "", map[string]any{"id": tr.id, "after": tr.next})
		if status != http.StatusOK {
			t.Fatalf("poll: %d %v", status, body)
		}
		tr.take(p)
	}
	return tr
}

// inPlace is the translated reply as a client puts it together (Translation only).
func (tr *translation) inPlace() string {
	var b strings.Builder
	for _, k := range tr.start.Blocks {
		b.WriteString(k.Prefix)
		if text, ok := tr.text[k.ID]; ok && !tr.kept[k.ID] {
			b.WriteString(strings.ReplaceAll(text, "\n", "\n"+k.Cont))
		} else {
			b.WriteString(k.Source)
		}
	}
	b.WriteString(*tr.start.Suffix)
	return b.String()
}

const streamReply = "# Install\n\nRun `npm install` and open [the guide](https://example.com/Guide).\n\n" +
	"- first item\n- second item\n\n> quoted words\n\n| Name | Note |\n|---|---|\n| build | passed |\n\n```sh\nmake all\n```\n\nThe end, $x$ stays."

// The events come in order: the layout first, then each block's pieces and its end, then done. The spans the model
// never saw come back unchanged, and the blocks put in place make the translated reply around the code it kept.
func TestStreamTranslationEvents(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{}
	m.serve(t, h)
	tr := translateAll(t, h.Service, streamReply, "zh-Hans")
	if tr.last != "done" || tr.events[0].Type != "start" {
		t.Fatalf("events %+v", tr.events)
	}
	for _, k := range tr.start.Blocks {
		if !tr.ended[k.ID] {
			t.Fatalf("block %s never ended", k.ID)
		}
	}
	want := "# INSTALL\n\nRUN `npm install` AND OPEN [THE GUIDE](https://example.com/Guide).\n\n" +
		"- FIRST ITEM\n- SECOND ITEM\n\n> QUOTED WORDS\n\n| NAME | NOTE |\n|---|---|\n| BUILD | PASSED |\n\n```sh\nmake all\n```\n\nTHE END, $x$ STAYS."
	if got := tr.inPlace(); got != want {
		t.Fatalf("in place:\n%s\nwant:\n%s", got, want)
	}
	if in := m.input(0); strings.Contains(in, "npm install") || strings.Contains(in, "example.com") || strings.Contains(in, "make all") || strings.Contains(in, "$x$") {
		t.Fatalf("the model read what it must not change:\n%s", in)
	}
	ends := 0
	for i, ev := range tr.events {
		if ev.Type == "end" {
			ends++
		}
		if (ev.Type == "done") != (i == len(tr.events)-1) {
			t.Fatalf("done is not last: %+v", tr.events)
		}
	}
	if ends != len(tr.start.Blocks) || m.calls.Load() != 1 {
		t.Fatalf("%d ends for %d blocks, %d model calls", ends, len(tr.start.Blocks), m.calls.Load())
	}
}

// The first piece reaches the client while the model is still writing: a poll answers as soon as there is
// something, without waiting for the rest.
func TestStreamTranslationFirstPieceBeforeTheModelEnds(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{gate: make(chan struct{}), piece: 4}
	m.serve(t, h)
	var opened sync.Once
	open := func() { opened.Do(func() { close(m.gate) }) }
	t.Cleanup(open)
	status, p, _ := translatePost(t, h.Service, "en", "", map[string]any{"text": "Hello there, my friend.\n\nSecond paragraph here.", "target": "zh-Hans", "stream": true})
	if status != http.StatusOK || len(p.Events) != 1 || p.Events[0].Type != "start" || len(p.Events[0].Blocks) != 2 {
		t.Fatalf("start: %d %+v", status, p)
	}
	var first []inboxtranslate.ReplyEvent
	for deadline := time.Now().Add(5 * time.Second); len(first) == 0 && time.Now().Before(deadline); {
		_, q, _ := translatePost(t, h.Service, "en", "", map[string]any{"id": p.ID, "after": p.Next})
		first, p.Next = q.Events, q.Next
	}
	if len(first) == 0 || first[0].Type != "delta" || first[0].ID != "1" || !strings.HasPrefix("HELLO THERE", first[0].Text) {
		t.Fatalf("first poll while the model writes: %+v", first)
	}
	open()
	tr := &translation{text: map[string]string{}, ended: map[string]bool{}, kept: map[string]bool{}, id: p.ID, next: p.Next}
	for tr.last == "" {
		_, q, _ := translatePost(t, h.Service, "en", "", map[string]any{"id": tr.id, "after": tr.next})
		tr.take(q)
	}
	if tr.last != "done" || tr.text["1"] != "HELLO THERE, MY FRIEND." || tr.text["2"] != "SECOND PARAGRAPH HERE." {
		t.Fatalf("%s %q", tr.last, tr.text)
	}
}

// The reply translation's waits, which the stream tests shorten (inboxtranslate/hooks.go).
var translatePollHold, translateIdle = inboxtranslate.ReplyTranslationWaits()

// A poll with nothing new waits at most translatePollHold and answers with no events and the same cursor.
func TestStreamTranslationPollHoldsBriefly(t *testing.T) {
	old := *translatePollHold
	*translatePollHold = 200 * time.Millisecond
	t.Cleanup(func() { *translatePollHold = old })
	h := newInboxHub(t)
	m := &streamModel{gate: make(chan struct{})}
	m.serve(t, h)
	t.Cleanup(func() { close(m.gate) })
	_, p, _ := translatePost(t, h.Service, "en", "", map[string]any{"text": "Hello there, my friend.", "target": "zh-Hans", "stream": true})
	for deadline := time.Now().Add(5 * time.Second); ; {
		_, q, _ := translatePost(t, h.Service, "en", "", map[string]any{"id": p.ID, "after": p.Next})
		p.Next = q.Next
		if len(q.Events) > 0 && time.Now().Before(deadline) {
			continue // the first delta came before the gate
		}
		break
	}
	began := time.Now()
	_, q, _ := translatePost(t, h.Service, "en", "", map[string]any{"id": p.ID, "after": p.Next})
	if took := time.Since(began); len(q.Events) != 0 || q.Next != p.Next || took < 150*time.Millisecond || took > 2*time.Second {
		t.Fatalf("held %s, events %+v next %d (was %d)", took, q.Events, q.Next, p.Next)
	}
}

// Translated once, the same reply comes back whole in the first answer, without the model.
func TestStreamTranslationCachedBlocks(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{}
	m.serve(t, h)
	first := translateAll(t, h.Service, streamReply, "zh-Hans")
	status, p, _ := translatePost(t, h.Service, "en", "", map[string]any{"text": streamReply, "target": "zh-Hans", "stream": true})
	again := &translation{text: map[string]string{}, ended: map[string]bool{}, kept: map[string]bool{}}
	again.take(p)
	if status != http.StatusOK || again.last != "done" || again.inPlace() != first.inPlace() || m.calls.Load() != 1 {
		t.Fatalf("again: %d %s, %d model calls\n%s", status, again.last, m.calls.Load(), again.inPlace())
	}
	// Another target is another translation.
	_ = translateAll(t, h.Service, streamReply, "ja")
	if m.calls.Load() != 2 {
		t.Fatalf("%d model calls; another target must ask the model", m.calls.Load())
	}
}

// A connection that drops mid-answer ends the translation with an error; the blocks it finished are kept, so asking
// again sends the model only the rest.
func TestStreamTranslationResumesAfterAFailure(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{cutAfter: 2}
	m.serve(t, h)
	reply := "First paragraph here.\n\nSecond paragraph here.\n\nThird paragraph here."
	tr := translateAll(t, h.Service, reply, "zh-Hans")
	if tr.last != "error" || tr.err.Code != "internal" || tr.err.Error == "" || !tr.ended["1"] || !tr.ended["2"] || tr.ended["3"] {
		t.Fatalf("%s %+v ended %v", tr.last, tr.err, tr.ended)
	}
	m.set(func(m *streamModel) { m.cutAfter = 0 })
	again := translateAll(t, h.Service, reply, "zh-Hans")
	if again.last != "done" || again.inPlace() != "FIRST PARAGRAPH HERE.\n\nSECOND PARAGRAPH HERE.\n\nTHIRD PARAGRAPH HERE." {
		t.Fatalf("%s %q", again.last, again.inPlace())
	}
	if in := m.input(1); strings.Contains(in, "First") || strings.Contains(in, "Second") || !strings.Contains(in, "Third") {
		t.Fatalf("the second call asked for blocks already translated:\n%s", in)
	}
}

// Cancelling stops the model's request at once; a client that stops polling is noticed after translateIdle.
func TestStreamTranslationCancelStopsTheModel(t *testing.T) {
	for _, how := range []string{"cancel", "idle"} {
		t.Run(how, func(t *testing.T) {
			old := *translateIdle
			*translateIdle = 300 * time.Millisecond
			t.Cleanup(func() { *translateIdle = old })
			h := newInboxHub(t)
			m := &streamModel{gate: make(chan struct{})}
			m.serve(t, h)
			t.Cleanup(func() { close(m.gate) })
			_, p, _ := translatePost(t, h.Service, "en", "dev-1", map[string]any{"text": "Hello there, my friend.", "target": "zh-Hans", "stream": true})
			if how == "cancel" {
				// Cancelled while the model writes (the first piece is out, the rest held back by the gate).
				for deadline := time.Now().Add(5 * time.Second); ; {
					_, q, _ := translatePost(t, h.Service, "en", "dev-1", map[string]any{"id": p.ID, "after": p.Next})
					if p.Next = q.Next; len(q.Events) > 0 || time.Now().After(deadline) {
						break
					}
				}
				if status, _, body := translatePost(t, h.Service, "en", "dev-1", map[string]any{"id": p.ID, "cancel": true}); status != http.StatusOK {
					t.Fatalf("cancel: %d %v", status, body)
				}
			}
			select {
			case <-m.cancelled:
			case <-time.After(5 * time.Second):
				t.Fatal("the model's request went on")
			}
			if how == "cancel" {
				if status, _, body := translatePost(t, h.Service, "en", "dev-1", map[string]any{"id": p.ID, "after": 0}); status != http.StatusNotFound || body["code"] != "translation_gone" {
					t.Fatalf("a cancelled translation: %d %v", status, body)
				}
			}
		})
	}
}

// Only the device that asked reads or cancels a translation; an unknown id is gone.
func TestStreamTranslationBelongsToItsDevice(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{}
	m.serve(t, h)
	_, p, _ := translatePost(t, h.Service, "en", "dev-1", map[string]any{"text": "Hello there.", "target": "zh-Hans", "stream": true})
	for _, c := range []struct{ device, id string }{{"dev-2", p.ID}, {"", p.ID}, {"dev-1", "nope"}} {
		status, _, body := translatePost(t, h.Service, "ja", c.device, map[string]any{"id": c.id, "after": 0})
		if status != http.StatusNotFound || body["code"] != "translation_gone" || body["error"] != i18n.T(i18n.Ja, "inbox-errors.translation_gone") {
			t.Fatalf("%+v: %d %v", c, status, body)
		}
	}
}

// A busy model is waited out once, the reader told why; still busy, the translation ends as the JSON route would
// answer, in the reader's language, with when to ask again.
func TestStreamTranslationBusyModel(t *testing.T) {
	ai.SetBusyPauseForTest(t, 50*time.Millisecond)
	h := newInboxHub(t)
	m := &streamModel{}
	m.busy.Store(1)
	m.serve(t, h)
	tr := translateAll(t, h.Service, "Hello there, my friend.", "zh-Hans")
	var wait *inboxtranslate.ReplyEvent
	for _, ev := range tr.events {
		if ev.Type == "wait" {
			e := ev
			wait = &e
		}
	}
	if tr.last != "done" || wait == nil || wait.Code != inboxtranslate.CodeModelBusy || wait.RetryAfter < 1 || wait.Error != i18n.T(i18n.En, "inbox-errors.translation_busy") {
		t.Fatalf("%s, wait %+v", tr.last, wait)
	}
	m.busy.Store(1 << 20)
	tr = translateAll(t, h.Service, "Another reply to translate.", "zh-Hans")
	if tr.last != "error" || tr.err.Code != inboxtranslate.CodeModelBusy || tr.err.RetryAfter < 1 || tr.err.Error != i18n.T(i18n.En, "inbox-errors.translation_busy") {
		t.Fatalf("%s %+v", tr.last, tr.err)
	}
}

// A model that declines answers the JSON route's model_refused, with its sentence.
func TestStreamTranslationRefused(t *testing.T) {
	h := newInboxHub(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, sse(evStartMessage, `message_delta {"type":"message_delta","delta":{"stop_reason":"refusal"}}`, `message_stop {"type":"message_stop"}`))
	}))
	t.Cleanup(srv.Close)
	h.in.mu.Lock()
	h.in.models[models.PurposeTranslate] = modelAt(t, srv.URL)
	h.in.mu.Unlock()
	tr := translateAll(t, h.Service, "Hello there, my friend.", "zh-Hans")
	if tr.last != "error" || tr.err.Code != assistantwire.CodeModelRefused || tr.err.Error != i18n.T(i18n.En, "inbox-errors.translation_refused") {
		t.Fatalf("%s %+v", tr.last, tr.err)
	}
}

const evStartMessage = `message_start {"type":"message_start","message":{"model":"m","usage":{"input_tokens":1,"output_tokens":1}}}`

func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		name, data, _ := strings.Cut(e, " ")
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", name, data)
	}
	return b.String()
}

// A block the model leaves out is asked for once more; left out again it keeps its source. When nothing came back
// at all, the translation is empty, as on the JSON route.
func TestStreamTranslationMissingBlocks(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{omit: map[string]bool{"2": true}}
	m.serve(t, h)
	tr := translateAll(t, h.Service, "First paragraph here.\n\nSecond paragraph here.", "zh-Hans")
	if tr.last != "done" || !tr.kept["2"] || tr.kept["1"] || m.calls.Load() != 2 || !strings.Contains(m.input(1), "Second") || strings.Contains(m.input(1), "First") {
		t.Fatalf("%s kept %v, %d calls, second input %q", tr.last, tr.kept, m.calls.Load(), m.input(1))
	}
	if tr.inPlace() != "FIRST PARAGRAPH HERE.\n\nSecond paragraph here." {
		t.Fatalf("in place %q", tr.inPlace())
	}
	m.set(func(m *streamModel) { m.omit = map[string]bool{"1": true} })
	tr = translateAll(t, h.Service, "Only one paragraph here.", "zh-Hans")
	if tr.last != "error" || tr.err.Code != "internal" || tr.err.Error != i18n.T(i18n.En, "inbox-errors.translation_empty") {
		t.Fatalf("%s %+v", tr.last, tr.err)
	}
}

// A block the model gives back unchanged keeps its source: nothing to show under it.
func TestStreamTranslationKeepsWhatIsAlreadyTranslated(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{translate: func(id, text string) string {
		if id == "1" {
			return text
		}
		return upperOutsideMarks(id, text)
	}}
	m.serve(t, h)
	tr := translateAll(t, h.Service, "Persona Hub\n\nSecond paragraph here.", "zh-Hans")
	if !tr.kept["1"] || tr.kept["2"] || tr.inPlace() != "Persona Hub\n\nSECOND PARAGRAPH HERE." {
		t.Fatalf("kept %v, in place %q", tr.kept, tr.inPlace())
	}
}

// A model answering whole (a server that ignores "stream", a launcher's CLI) still translates every block.
func TestStreamTranslationWholeAnswer(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{whole: true}
	m.serve(t, h)
	tr := translateAll(t, h.Service, streamReply, "zh-Hans")
	if tr.last != "done" || !strings.HasPrefix(tr.inPlace(), "# INSTALL\n\nRUN `npm install`") {
		t.Fatalf("%s %q", tr.last, tr.inPlace())
	}
}

// The model is asked with the Translation row's effort, as text and mail translation are (#21578), not with thinking
// forced off.
func TestStreamTranslationUsesTheConfiguredEffort(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{effort: "low"}
	m.serve(t, h)
	tr := translateAll(t, h.Service, streamReply, "zh-Hans")
	m.mu.Lock()
	bodies := m.bodies
	m.mu.Unlock()
	if tr.last != "done" || len(bodies) != 1 {
		t.Fatalf("%s, %d model calls", tr.last, len(bodies))
	}
	body := bodies[0]
	config, _ := body["output_config"].(map[string]any)
	if config["effort"] != "low" || body["thinking"] != nil {
		t.Fatalf("the model was asked with output_config %v and thinking %v, want effort low as configured", body["output_config"], body["thinking"])
	}
}

// A reply already in the target language asks the model nothing: no blocks, done at once.
func TestStreamTranslationAlreadyInTheTarget(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{}
	m.serve(t, h)
	status, p, _ := translatePost(t, h.Service, "en", "", map[string]any{"text": "## 安装\n\n先运行 `npm install`，然后打开设置页面。", "target": "zh-Hans", "stream": true})
	tr := &translation{text: map[string]string{}, ended: map[string]bool{}, kept: map[string]bool{}}
	tr.take(p)
	if status != http.StatusOK || tr.last != "done" || len(tr.start.Blocks) != 0 || m.calls.Load() != 0 {
		t.Fatalf("%d %+v, %d calls", status, tr.events, m.calls.Load())
	}
}

// What the JSON route refuses, the stream refuses the same way, before the model; without "stream" the route answers
// one translation as before.
func TestStreamTranslationInput(t *testing.T) {
	h := newInboxHub(t)
	m := &streamModel{}
	m.serve(t, h)
	for _, body := range []map[string]any{
		{"text": "", "target": "zh-Hans", "stream": true},
		{"text": strings.Repeat("x", inboxtranslate.MessageTextMax+1), "target": "zh-Hans", "stream": true},
		{"text": "Hello there.", "target": "xx", "stream": true},
	} {
		if status, _, plain := translatePost(t, h.Service, "en", "", body); status != http.StatusBadRequest || plain["error"] == "" {
			t.Fatalf("%v: %d %v", body["target"], status, plain)
		}
	}
	if m.calls.Load() != 0 {
		t.Fatal("refused input reached the model")
	}
	answer, _ := json.Marshal(map[string][]string{"texts": {"你好"}})
	h.in.mu.Lock()
	h.in.models[models.PurposeTranslate] = fakeModel(t, string(answer))
	h.in.mu.Unlock()
	status, _, plain := translatePost(t, h.Service, "en", "", map[string]any{"text": "Hello there.", "target": "zh-Hans", "stream": false})
	if status != http.StatusOK || plain["text"] != "你好" || len(plain) != 1 {
		t.Fatalf("the JSON route: %d %v", status, plain)
	}
}

// Each translation logs, when it ends, how long the reader waited for its first text and for the whole, with its
// blocks and how many the cache had, and none of the reply's words (#21767): a translation the model wrote, the same
// one again from the cache, and one whose connection dropped.
func TestStreamTranslationLogsItsTimings(t *testing.T) {
	h := newInboxHub(t)
	var logs logBuffer
	h.Service.logf = logs.logf
	m := &streamModel{}
	m.serve(t, h)
	line := regexp.MustCompile(`translate: message: (\w+) in \d+ ms, (first text after \d+ ms|no text); (\d+) blocks, (\d+) from the cache`)
	timings := func() [][]string { return line.FindAllStringSubmatch(logs.String(), -1) }

	tr := translateAll(t, h.Service, streamReply, "zh-Hans")
	blocks := strconv.Itoa(len(tr.start.Blocks))
	got := timings()
	if len(got) != 1 || got[0][1] != "done" || got[0][2] == "no text" || got[0][3] != blocks || got[0][4] != "0" {
		t.Fatalf("after the first translation, %d blocks:\n%s", len(tr.start.Blocks), logs.String())
	}
	_ = translateAll(t, h.Service, streamReply, "zh-Hans")
	if got = timings(); len(got) != 2 || got[1][1] != "done" || got[1][3] != blocks || got[1][4] != blocks {
		t.Fatalf("after the cached one:\n%s", logs.String())
	}
	m.set(func(m *streamModel) { m.cutAfter = 1 })
	dropped := translateAll(t, h.Service, "First paragraph here.\n\nSecond paragraph here.", "ja")
	if got = timings(); dropped.last != "error" || len(got) != 3 || got[2][1] != dropped.err.Code || got[2][2] == "no text" || got[2][3] != "2" {
		t.Fatalf("after a dropped connection (%s %s):\n%s", dropped.last, dropped.err.Code, logs.String())
	}
	for _, words := range []string{"INSTALL", "Install", "FIRST", "paragraph"} {
		if strings.Contains(logs.String(), words) {
			t.Fatalf("the log has the reply's words (%q):\n%s", words, logs.String())
		}
	}
}
