package inboxtranslate

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/i18n"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/answerlang"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Translation (docs/apple/ios.md "Translation") is the manager's. The app decides what needs translating (its own setting, its
// own language detection) and asks (POST /api/v1/translate, /api/v1/translate/mail, relayed by the hub); the manager
// asks the translation model (purpose "translate": a cheap one is enough) and keeps the answers in memory, so opening
// the same mail again is instant. Mail is translated by reference (the hub reads the message: inbox.mail_body,
// readable), short texts (Feishu messages of chosen chats) in batches.
//
// New mail is translated as it comes in, not when it is opened (2026-11-01): after each mail collection, open mail
// items whose text is in another script than a target some device asked for (Settings › Translation sent to the hub with the
// device's prefs, InboxConfig.Translate) get the translation stored on the item. The list shows the translated subject
// and preview; opening the mail finds the whole translation there (Host.StoredMailTranslation). That pass and the
// translations the items keep are the inbox's, so they stay in the root package (inboxtranslate_wire.go).

const (
	translateBatch    = 30    // texts in one request
	ShortTextMax      = 2000  // characters of one short text
	translateMailText = 12000 // characters of a mail body translated
	MessageTextMax    = 32000 // a complete reply; longer messages are refused, never silently clipped
	translateCacheMax = 4000
)

type translateCache struct {
	mu sync.Mutex
	m  map[string]string
}

func (c *translateCache) get(k string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[k]
	return v, ok
}

func (c *translateCache) put(k, v string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= translateCacheMax {
		c.m = map[string]string{} // crude, but a day's worth of mail fits many times over
	}
	c.m[k] = v
}

func translateKey(parts ...string) string {
	sum := sha1.Sum([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// Fingerprint names the translation model now (the models component's models_resolve.go): a changed model does not
// answer from the cache.
func (c *Component) Fingerprint(ctx context.Context) (string, error) {
	return c.host.Models().ModelFingerprint(ctx, models.PurposeTranslate)
}

// Texts translates short texts, keeping their order; cached ones are not sent again.
func (c *Component) Texts(ctx context.Context, texts []string, target string) ([]string, error) {
	return c.translateTextsLimit(ctx, texts, target, ShortTextMax)
}

func (c *Component) translateTextsLimit(ctx context.Context, texts []string, target string, limit int) ([]string, error) {
	lang, ok := assistantwire.TranslateLanguages[target]
	if !ok {
		return nil, i18n.ErrEnglish("inbox-errors.translation_target", i18n.Args{"target": strconv.Quote(target)})
	}
	fingerprint, err := c.Fingerprint(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(texts))
	source := make([]string, len(texts))
	var todo []int
	for i, t := range texts {
		// A reply's leading indentation can be Markdown code, unlike a normalized short text.
		if limit == ShortTextMax {
			t = strings.TrimSpace(t)
		}
		source[i] = t
		if strings.TrimSpace(t) == "" {
			continue
		}
		if v, ok := c.translations.get(translateKey("t", strconv.Itoa(limit), fingerprint, target, t)); ok {
			out[i] = v
		} else {
			todo = append(todo, i)
		}
	}
	if len(todo) == 0 {
		return out, nil
	}
	in := make([]string, len(todo))
	total := 0
	for j, i := range todo {
		in[j] = textfmt.Clip(source[i], limit)
		total += len([]rune(in[j]))
	}
	body, _ := json.Marshal(map[string]any{"texts": in})
	var res struct {
		Texts []string `json:"texts"`
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// A reasoning model spends hidden tokens first (docs/lessons/agents.md): leave plenty.
	if err := c.host.ModelJSON(cctx, models.PurposeTranslate, prompts.RenderTranslateTexts(prompts.Translation{Language: answerlang.Of(c.host.Hello(ctx).Locale), Target: lang}), string(body), min(4000+total*3, 32000), &res); err != nil {
		return nil, err
	}
	if len(res.Texts) != len(in) {
		return nil, i18n.ErrEnglish("inbox-errors.translation_count", i18n.Args{"actual": len(res.Texts), "expected": len(in)})
	}
	for j, i := range todo {
		v := res.Texts[j]
		if limit == ShortTextMax {
			v = strings.TrimSpace(v)
		}
		out[i] = v
		if strings.TrimSpace(v) != "" {
			c.translations.put(translateKey("t", strconv.Itoa(limit), fingerprint, target, source[i]), v)
		}
	}
	return out, nil
}

// MailTranslation is POST /api/v1/translate/mail's answer.
type MailTranslation struct {
	ModelFingerprint string `json:"model_fingerprint,omitempty"`
	Subject          string `json:"subject"`
	Text             string `json:"text"`
	Clipped          bool   `json:"clipped,omitempty"` // the body was longer than translated
}

// Mail translates one message's subject and body (the HTML version as readable text when there is no text
// part): the translation the inbox keeps of it when there is one by the same model, else a new one.
func (c *Component) Mail(ctx context.Context, ref assistantwire.InboxMailRef, target string) (MailTranslation, error) {
	if _, ok := assistantwire.TranslateLanguages[target]; !ok {
		return MailTranslation{}, i18n.ErrEnglish("inbox-errors.translation_target", i18n.Args{"target": strconv.Quote(target)})
	}
	fingerprint, err := c.Fingerprint(ctx)
	if err != nil {
		return MailTranslation{}, err
	}
	if t, ok := c.host.StoredMailTranslation(ctx, ref, target, fingerprint); ok { // translated when it came in
		return t, nil
	}
	return c.MailFresh(ctx, ref, target, fingerprint)
}

// MailFresh is Mail without the inbox's translation (the background pass makes those).
func (c *Component) MailFresh(ctx context.Context, ref assistantwire.InboxMailRef, target, fingerprint string) (MailTranslation, error) {
	lang, ok := assistantwire.TranslateLanguages[target]
	if !ok {
		return MailTranslation{}, i18n.ErrEnglish("inbox-errors.translation_target", i18n.Args{"target": strconv.Quote(target)})
	}
	folder := assistantwire.MailFolderKey(ref.AccountID, ref.Mailbox)
	generation := c.host.MailGeneration(folder)
	key := translateKey("m", fingerprint, folder, fmt.Sprint(generation), fmt.Sprint(ref.UID), target)
	if v, ok := c.translations.get(key); ok {
		var t MailTranslation
		if json.Unmarshal([]byte(v), &t) == nil {
			return t, nil
		}
	}
	ref.Readable = true
	m, err := c.host.MailBody(ctx, ref)
	if err != nil {
		return MailTranslation{}, err
	}
	text := strings.TrimSpace(m.Text)
	var t MailTranslation
	if r := []rune(text); len(r) > translateMailText {
		text, t.Clipped = string(r[:translateMailText]), true
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	language := answerlang.Of(c.host.Hello(ctx).Locale)
	in := prompts.RenderTranslateMailInput(language, m.Subject, text)
	if err := c.host.ModelJSON(cctx, models.PurposeTranslate, prompts.RenderTranslateMail(prompts.Translation{Language: language, Target: lang}), in, min(4000+len([]rune(in))*3, 48000), &t); err != nil {
		return MailTranslation{}, err
	}
	t.Subject, t.Text = strings.TrimSpace(t.Subject), strings.TrimSpace(t.Text)
	if t.Text == "" && text != "" {
		return MailTranslation{}, i18n.ErrEnglish("inbox-errors.translation_empty")
	}
	t.ModelFingerprint = fingerprint
	raw, _ := json.Marshal(t)
	c.translations.put(key, string(raw))
	return t, nil
}

// CodeModelQuota: the translation model's account has no quota left (HTTP 429). The call may have been sent (a
// launcher's CLI answered with its limit) or put off (the connection is held for a used-up quota).
const CodeModelQuota = "model_quota"

// CodeModelBusy: the translation model's connection is held for a busy answer (its account at its concurrency limit,
// the upstream overloaded; ai.ReasonBusy): HTTP 429 with Retry-After, the seconds left of the pause.
const CodeModelBusy = "model_busy"

// translateBusyWait is the longest busy pause a translation someone is waiting for sits out in its request
// (translateWaitingOut).
const translateBusyWait = 10 * time.Second

// busyPause is the busy pause err is, nil for any other error (a used-up quota included).
func busyPause(err error) *ai.PausedError {
	var p *ai.PausedError
	if errors.As(err, &p) && p.Reason == ai.ReasonBusy {
		return p
	}
	return nil
}

// translateWaitingOut runs a translation someone is waiting for (the routes; the Inbox's background pass leaves a
// paused one for its next pass). A busy answer holds the model's connection for a few seconds (ai/limit.go: five
// the first time), and the reader used to get a gateway error for a pause they would hardly have noticed: a pause
// of translateBusyWait or less is sat out until it ends, inside ctx's deadline, and the translation is sent once
// more. A longer pause, a deadline that comes first, or a second busy answer is the caller's error (model_busy).
func translateWaitingOut[T any](ctx context.Context, c *Component, route string, run func() (T, error)) (T, error) {
	out, err := run()
	p := busyPause(err)
	if p == nil {
		return out, err
	}
	wait := time.Until(p.Until)
	if wait > translateBusyWait {
		return out, err
	}
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(p.Until) {
		return out, err
	}
	c.host.Logf("translate: %s: %s: %v; sent again when the pause ends", route, CodeModelBusy, err)
	if wait > 0 {
		ends := time.NewTimer(wait)
		defer ends.Stop()
		select {
		case <-ctx.Done():
			return out, err
		case <-ends.C:
		}
	}
	if ctx.Err() != nil {
		return out, err
	}
	return run()
}

// writeTranslateError answers a failed translation of route and logs why. Expected service failures keep their own
// code and status. A model that declined the text (ai.ErrRefused) and a used-up quota are the reader's to act on, so
// they get a code and a sentence of their own instead of the gateway error clients word as "try again later" (#18444):
// the same text is declined again, and a quota comes back only when it resets. A connection still held for a busy
// answer (translateWaitingOut sat out a short pause already) is 429 model_busy with Retry-After, the pause left: a
// client may ask once more then (#20110). Anything else stays 502. The manager's answer reaches the client as bytes,
// so the hub's request log never says why it failed: this line does. It holds the error's words, never the text to
// translate.
func (c *Component) writeTranslateError(w http.ResponseWriter, route string, err error) {
	f := translateFailureOf(err)
	if f.gateway {
		c.host.Logf("translate: %s: %v", route, err)
		apierr.Write(w, http.StatusBadGateway, err)
		return
	}
	c.host.Logf("translate: %s: %s: %v", route, f.code, err)
	if f.retryAfter > 0 { // still busy after translateWaitingOut: when to ask again, not a gateway error
		w.Header().Set("Retry-After", strconv.Itoa(f.retryAfter))
	}
	apierr.WriteCode(w, f.status, f.code, f.words)
}

// Routes are the translation's routes (the root's inboxRoutes serves them).
func (c *Component) Routes() {
	c.host.Handle("POST /api/v1/translate/message", func(w http.ResponseWriter, r *http.Request) {
		var in translateRequest
		err := json.NewDecoder(r.Body).Decode(&in)
		if err == nil && c.serveTranslateStream(w, r, in) { // block by block (inbox_translate_stream.go)
			return
		}
		if err != nil || strings.TrimSpace(in.Text) == "" || utf8.RuneCountInString(in.Text) > MessageTextMax {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("inbox-errors.translation_message_size", i18n.Args{"max": MessageTextMax}))
			return
		}
		out, err := translateWaitingOut(r.Context(), c, "message", func() ([]string, error) {
			return c.translateTextsLimit(r.Context(), []string{in.Text}, in.Target, MessageTextMax)
		})
		if err != nil {
			c.writeTranslateError(w, "message", err)
			return
		}
		if strings.TrimSpace(out[0]) == "" {
			c.writeTranslateError(w, "message", i18n.ErrEnglish("inbox-errors.translation_empty"))
			return
		}
		apierr.WriteJSON(w, map[string]string{"text": out[0]})
	})
	c.host.Handle("POST /api/v1/translate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Texts  []string `json:"texts"`
			Target string   `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Texts) == 0 || len(in.Texts) > translateBatch {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("inbox-errors.translation_batch", i18n.Args{"max": translateBatch}))
			return
		}
		out, err := translateWaitingOut(r.Context(), c, "texts", func() ([]string, error) {
			return c.Texts(r.Context(), in.Texts, in.Target)
		})
		if err != nil {
			c.writeTranslateError(w, "texts", err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"texts": out})
	})
	c.host.Handle("POST /api/v1/translate/mail", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			AccountID string `json:"account_id"`
			UID       uint32 `json:"uid"`
			Mailbox   string `json:"mailbox"`
			Target    string `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.AccountID == "" || in.UID == 0 {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("inbox-errors.mail_target_required"))
			return
		}
		if in.Mailbox == "" {
			in.Mailbox = "INBOX"
		}
		ref := assistantwire.InboxMailRef{AccountID: in.AccountID, UID: in.UID, Mailbox: in.Mailbox}
		t, err := translateWaitingOut(r.Context(), c, "mail", func() (MailTranslation, error) { return c.Mail(r.Context(), ref, in.Target) })
		if err != nil {
			c.writeTranslateError(w, "mail", err)
			return
		}
		apierr.WriteJSON(w, t)
	})
}
