package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// Secret fills in browser_run (docs/extensions/secret-providers.md "Filling a page in the browser", #20352): a script's
// page.fill(target, {secret: "op://…"}) fills a field with a value from a secret provider that the assistant never
// sees. Before the call:
//
//   - The references are the script's string literals of a scheme an enabled provider claims (scriptSecretRefs).
//   - The assistant's side says the computer can take them (Options.SecretFillReady: the hub vouches for approvals,
//     the node announces browser_secret_fill), each provider describes its item anew with its websites and the field's
//     kind (fillFacts), and the page's site when the call starts (a probe) is https and on every item's websites, the
//     same host or a subdomain (extension.FillSiteMatches). Any of these failing is the tool's error: no card, nothing
//     read.
//   - The hand-off card, as the assistant shows it (Options.ApproveSecretFill), or Always rules per item, site and
//     computer in a turn the user sent themselves.
//
// After it: each value is resolved (purpose fill, recorded on its provider), sealed to a one-time key of the Mac's node
// and staged there over this manager's own connection (secret.stage with fill), and the call carries the ticket, the
// site and each item's websites. The node fills from processes of its own, refuses a field off the approved site (or
// in a frame whose own origin is not on every item's websites), and hides the values in what comes back
// (node/browser_fill.go). Values are never in the tool's answer, a log, an error or an audit detail.

// fillReference is one string literal of a script: a JavaScript string without escapes or interpolation, as a
// reference is written.
var fillLiteral = lazyre.New("\"([^\"\\\\\\n]*)\"|'([^'\\\\\\n]*)'|`([^`\\\\$]*)`")

// scriptSecretRefs are the references script holds as string literals, of schemes an enabled provider claims, in the
// order they first appear.
func (h *Manager) scriptSecretRefs(script string) []string {
	var refs []string
	for _, m := range fillLiteral.FindAllStringSubmatch(script, -1) {
		lit := m[1] + m[2] + m[3]
		if !strings.Contains(lit, "://") || slices.Contains(refs, lit) {
			continue
		}
		if _, ok := h.SecretProviderOf(lit); ok {
			refs = append(refs, lit)
		}
	}
	return refs
}

// fillItem is the item a reference names, the part an Always rule covers: scheme://vault/item.
func fillItem(ref string) string {
	scheme, rest, _ := strings.Cut(ref, "://")
	rest, _, _ = strings.Cut(rest, "?")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 {
		return ref
	}
	return scheme + "://" + parts[0] + "/" + parts[1]
}

// fillField is the field a reference names, for the card: its last part, without a query.
func fillField(ref string) string {
	_, rest, _ := strings.Cut(ref, "://")
	rest, _, _ = strings.Cut(rest, "?")
	return clip(rest[strings.LastIndexByte(rest, '/')+1:], 40)
}

// fillFact is what a fill needs to know of a reference: its provider, its words, the item's websites, its kind.
type fillFact struct {
	ref      string
	prov     extension.SecretProvider
	words    string
	websites []string
	kind     proto.SecretKind
}

// fillFacts asks the provider about reference every time, never from the kept words: a website just added to the
// item, or taken off it, counts at once.
func (ps *extensions) fillFacts(ctx context.Context, reference string) (fillFact, error) {
	prov, hp, err := ps.secretProvider(reference)
	if err != nil {
		return fillFact{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, secretCallTimeout)
	defer cancel()
	res, err := buswire.Call(cctx, hp.proc, extwire.SecretsDescribeMethod,
		wire.SecretsDescribeParams{Contribution: prov.Contribution, Reference: reference})
	if err != nil {
		return fillFact{}, providerError(prov, err, cctx.Err() != nil && ctx.Err() == nil)
	}
	f := fillFact{ref: reference, prov: prov, kind: proto.SecretKind(res.Kind)}
	f.words = providerWords(strings.Join(nonEmpty(res.Title, res.Detail), " · "), 120)
	if strings.Contains(f.words, "://") {
		f.words = "" // a provider that names nothing gets the reference itself, which the card never shows
	}
	for _, w := range res.Websites {
		if len(f.websites) < 50 {
			f.websites = append(f.websites, providerWords(w, 300))
		}
	}
	switch f.kind {
	case proto.SecretKindConcealed, proto.SecretKindOTP, proto.SecretKindText:
	default:
		f.kind = proto.SecretKindConcealed // a kind the provider did not say: the strictest
	}
	return f, nil
}

func nonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
}

// fillProbe is the origin of the call's page p1 now, asked of the Mac's node.
func (h *Manager) fillProbe(ctx context.Context, m *Machine, session string) (string, error) {
	var res proto.ComputerResult
	if err := m.callBuiltin(ctx, "browser.call", map[string]any{"session": session, "probe": true}, &res); err != nil {
		return "", err
	}
	var page struct {
		URL   string `json:"url"`
		Error string `json:"error"`
	}
	if json.Unmarshal(res.Output, &page) != nil || page.Error != "" {
		return "", errors.New("the browser did not say which page it shows")
	}
	u, err := url.Parse(page.URL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("the page is not on a website (%s): open the sign-in page in an earlier browser_run call, then fill it", clip(page.URL, 120))
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// callBrowserWithSecrets is browser_run for a script that fills references: in, the call's params so far.
func (h *Manager) callBrowserWithSecrets(ctx context.Context, m *Machine, sessionID, script string, in map[string]any, refs []string) proto.ToolResult {
	fail := func(format string, args ...any) proto.ToolResult {
		return proto.TextResult("Nothing was filled: "+fmt.Sprintf(format, args...), true)
	}
	if len(refs) > proto.SecretFillMost {
		return fail("a call fills at most %d references", proto.SecretFillMost)
	}
	if h.opts.SecretFillReady == nil || h.opts.ApproveSecretFill == nil || h.extensions == nil {
		return fail("this manager cannot fill secrets")
	}
	if err := h.opts.SecretFillReady(ctx, m.cfg.ID); err != nil {
		return fail("%v", err)
	}
	facts := make([]fillFact, 0, len(refs))
	for _, ref := range refs {
		f, err := h.extensions.fillFacts(ctx, ref)
		if err != nil {
			return fail("%s: %s", fillField(ref), secretText(err, h.userLang()))
		}
		facts = append(facts, f)
	}
	session := in["session"].(string)
	site, err := h.fillProbe(ctx, m, session)
	if err != nil {
		return fail("%v", err)
	}
	for _, f := range facts {
		if len(f.websites) == 0 {
			return fail("%s has no website saved in %s, so Persona cannot tell it belongs to %s: the user adds the site to the item first",
				fillName(f), f.prov.Name, site)
		}
		if !extension.FillSiteMatches(site, f.websites) {
			return fail("the page is on %s, which is not one of the websites saved for %s (%s): Persona fills an item only on its own sites, over https",
				site, fillName(f), clip(strings.Join(f.websites, ", "), 300))
		}
	}
	items := make([]string, 0, len(facts))
	card := proto.SecretHandoffInput{Agent: i18n.T(h.userLang(), "hub-browser.fill_agent"), MachineName: m.name(), Cwd: site,
		Site: strings.TrimPrefix(site, "https://")}
	card.Prompt, _, _ = strings.Cut(strings.TrimSpace(script), "\n")
	for _, ref := range refs { // the card names items, never a reference
		card.Prompt = strings.ReplaceAll(card.Prompt, ref, "…")
	}
	card.Prompt = clip(card.Prompt, 200)
	for _, f := range facts {
		if it := fillItem(f.ref); !slices.Contains(items, it) {
			items = append(items, it)
		}
		card.Variables = append(card.Variables, proto.SecretHandoffVariable{Name: fillField(f.ref), Provider: f.prov.Extension,
			ProviderName: f.prov.Name, Title: f.words})
	}
	by := h.assistantAsker(sessionID, m.cfg.ID)
	approvedBy, answer, err := h.opts.ApproveSecretFill(ctx, by.machine, by.session, m.cfg.ID, site, items, card)
	if err != nil {
		return fail("%v", err)
	}
	if approvedBy == "" {
		return proto.TextResult(answer, true)
	}
	// The ego confirmation setting asks before any script; a card the user just approved already asked.
	if approvedBy == "rule" && h.machineExtension(egoExtensionID).Confirm {
		first, _, _ := strings.Cut(strings.TrimSpace(script), "\n")
		args, _ := json.Marshal(map[string]any{"machine": m.cfg.ID, "script": script})
		if r, _ := h.approveCardWithClass(ctx, by, "browser_run", i18n.T(h.userLang(), "hub-browser.confirm_script",
			i18n.Args{"machine": m.name(), "line": first}), args, proto.DecisionInPerson, false); r.Allow == nil || !*r.Allow {
			return notApprovedResolution(r)
		}
	}
	host := site[strings.Index(site, "://")+3:]
	values := make([][]byte, 0, len(facts))
	defer func() {
		for _, v := range values {
			clear(v)
		}
	}()
	for _, f := range facts {
		if p, ok := h.SecretProviderOf(f.ref); !ok || p.Extension != f.prov.Extension {
			return fail("%s: its provider changed since the card", fillName(f))
		}
		v, err := h.ResolveSecret(ctx, f.ref, wire.SecretPurpose{Kind: proto.SecretFillPurpose, ID: host, Machine: m.cfg.ID}, approvedBy)
		if err != nil {
			return fail("%s could not be read after the approval: %s", fillName(f), secretText(err, h.userLang()))
		}
		b := []byte(v)
		if len(b) > proto.SecretFillValueMost || !utf8.Valid(b) || strings.ContainsRune(v, 0) {
			clear(b)
			return fail("%s is not text Persona can fill", fillName(f))
		}
		values = append(values, b)
	}
	ticket, err := h.stageFill(ctx, m, values)
	if err != nil {
		return fail("the values could not be handed to %s: %v", m.name(), err)
	}
	sec := proto.BrowserSecretFill{Ticket: ticket, Site: site}
	for _, f := range facts {
		sec.Items = append(sec.Items, proto.BrowserSecretItem{Ref: f.ref, Kind: f.kind})
		// The same lists site was matched against: the node fills inside a frame of another origin only when that
		// frame would have passed this check as the page.
		sec.FrameWebsites = append(sec.FrameWebsites, f.websites)
	}
	in["secrets"] = sec
	start := time.Now()
	var res proto.ComputerResult
	callErr := m.callBuiltin(ctx, "browser.call", in, &res)
	h.logf("[%s] browser_run for %s with %d secret reference(s): %d bytes, %v, %s", m.cfg.ID, convID(sessionID), len(facts),
		len(script), time.Since(start).Round(time.Millisecond), map[bool]string{true: "failed", false: "ok"}[callErr != nil])
	if callErr != nil {
		return proto.TextResult(callErr.Error(), true)
	}
	return browserResult(&res)
}

// fillName is a reference's item for the model: the provider's words, else the field alone (never the reference).
func fillName(f fillFact) string {
	if f.words != "" {
		return "“" + f.words + "”"
	}
	return "“" + fillField(f.ref) + "”"
}

// secretText is a provider's error in l.
func secretText(err error, l i18n.Lang) string {
	var se *SecretError
	if errors.As(err, &se) {
		return se.Text(l)
	}
	return err.Error()
}

// stageFill seals values to a one-time key of m's node and stages them there, over this manager's own connection
// (Devices.CallNode: the hub never relays a stage): the ticket the call carries.
func (h *Manager) stageFill(ctx context.Context, m *Machine, values [][]byte) (string, error) {
	var key proto.SecretStageResult
	if err := m.call(ctx, proto.MethodSecretStage, proto.SecretStageParams{Check: true, Fill: true}, &key); err != nil {
		return "", err
	}
	sealed, err := proto.SealSecretFill(key.Key, key.KeyID, values)
	if err != nil {
		return "", err
	}
	var staged proto.SecretStageResult
	if err := m.call(ctx, proto.MethodSecretStage, proto.SecretStageParams{KeyID: key.KeyID, Sealed: sealed, Fill: true}, &staged); err != nil {
		return "", err
	}
	if staged.Ticket == "" {
		return "", errors.New("the node gave no ticket")
	}
	return staged.Ticket, nil
}
