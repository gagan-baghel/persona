package serve

import (
	"errors"
	"maps"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/connector"
)

const (
	outboundChannelMaxBytes        = 64
	outboundTargetMaxBytes         = 256
	outboundResolvedTargetMaxBytes = 256
	outboundReplyToMaxBytes        = 256
	outboundSourceAccountMaxBytes  = 128
	outboundRequestKeyMaxBytes     = 200
	outboundOptionKeyMaxBytes      = 128
	outboundReplyPreviewMaxRunes   = 200
	outboundTextMaxRunes           = 16384
	outboundMentionsMaxItems       = 100
)

func cleanOutboundToken(raw string, maxBytes int, allowSpace bool) (string, bool) {
	val := strings.TrimSpace(raw)
	if val == "" {
		return "", true
	}
	if len(val) > maxBytes || !utf8.ValidString(val) || strings.HasPrefix(val, "-") {
		return "", false
	}
	for _, r := range val {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Cf, r) {
			return "", false
		}
		if !allowSpace && (r == ' ' || unicode.IsSpace(r)) {
			return "", false
		}
	}
	return val, true
}

// CleanOutboundCanonicalTarget trims and validates a canonical conversation
// target token, rejecting oversized values, leading '-', invalid UTF-8,
// control/whitespace/Unicode Cf format characters, path separators, dot-dot
// traversal, and URL query/fragment/percent delimiters. Returns "" when empty
// or unsafe.
func CleanOutboundCanonicalTarget(raw string) string {
	val, ok := cleanOutboundToken(raw, outboundTargetMaxBytes, false)
	if !ok || val == "" || val == "." || strings.Contains(val, "..") || strings.HasPrefix(val, "-") {
		return ""
	}
	for i := 0; i < len(val); i++ {
		switch val[i] {
		case '/', '\\', '?', '#', '%':
			return ""
		}
	}
	return val
}

// SanitizeOutboundPrepareParams trims and validates outbound.prepare fields on
// the serve/proc wire boundary, enforcing schema length caps and rejecting
// unsafe control, whitespace, Unicode Cf format, or path-traversal characters.
func SanitizeOutboundPrepareParams(p *OutboundPrepareParams) error {
	ch, ok := cleanOutboundToken(p.Channel, outboundChannelMaxBytes, false)
	if !ok || ch == "" {
		return errors.New("outbound.prepare needs a valid channel")
	}
	target := CleanOutboundCanonicalTarget(p.Target)
	if target == "" {
		return errors.New("outbound.prepare needs a valid target")
	}
	if !utf8.ValidString(p.Text) || utf8.RuneCountInString(p.Text) > outboundTextMaxRunes {
		return errors.New("outbound.prepare received invalid text")
	}
	if len(p.Mentions) > outboundMentionsMaxItems {
		return errors.New("outbound.prepare exceeded maximum mentions")
	}
	replyTo, ok := cleanOutboundToken(p.ReplyTo, outboundReplyToMaxBytes, false)
	if !ok {
		return errors.New("outbound.prepare received an invalid reply_to")
	}
	sourceAccount, ok := cleanOutboundToken(p.SourceAccount, outboundSourceAccountMaxBytes, false)
	if !ok {
		return errors.New("outbound.prepare received an invalid source_account")
	}
	p.Channel = ch
	p.Target = target
	p.ReplyTo = replyTo
	p.SourceAccount = sourceAccount
	return nil
}

// SanitizeOutboundPrepareResult normalizes outbound.prepare responses on the
// serve/proc wire boundary, dropping payloads on unsupported channels,
// stripping invalid or unsafe canonical_target values, and cleaning
// reply_preview into a bounded single-line display string.
func SanitizeOutboundPrepareResult(res OutboundPrepareResult) OutboundPrepareResult {
	if !res.Supported {
		return OutboundPrepareResult{Supported: false}
	}
	res.CanonicalTarget = CleanOutboundCanonicalTarget(res.CanonicalTarget)
	res.ReplyPreview = cleanOutboundReplyPreview(res.ReplyPreview, outboundReplyPreviewMaxRunes)
	return res
}

func cleanOutboundReplyPreview(raw string, maxRunes int) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		if raw[i] == 0x1b {
			i++
			if i >= len(raw) {
				break
			}
			switch raw[i] {
			case '[':
				i++
				for i < len(raw) && raw[i] >= 0x30 && raw[i] <= 0x3f {
					i++
				}
				for i < len(raw) && raw[i] >= 0x20 && raw[i] <= 0x2f {
					i++
				}
				if i < len(raw) && raw[i] >= 0x40 && raw[i] <= 0x7e {
					i++
				}
			case ']':
				i++
				for i < len(raw) {
					if raw[i] == 0x07 {
						i++
						break
					}
					if raw[i] == 0x1b && i+1 < len(raw) && raw[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
			default:
				if raw[i] >= 0x40 && raw[i] <= 0x5f {
					i++
				}
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(raw[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if r == '\r' || r == '\n' || r == '\t' || r == 0x2028 || r == 0x2029 {
			b.WriteByte(' ')
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(clean)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return clean
}

// SanitizeOutboundSendParams trims and validates outbound.send fields on the
// serve/proc wire boundary, enforcing schema length caps, non-blank valid text,
// and refusing reply_in_thread without a valid reply_to reference.
func SanitizeOutboundSendParams(p *OutboundSendParams) error {
	reqKey, ok := cleanOutboundToken(p.RequestKey, outboundRequestKeyMaxBytes, false)
	if !ok || reqKey == "" {
		return errors.New("outbound.send needs a valid request_key")
	}
	optKey, ok := cleanOutboundToken(p.OptionKey, outboundOptionKeyMaxBytes, false)
	if !ok || optKey == "" {
		return errors.New("outbound.send needs a valid option_key")
	}
	ch, ok := cleanOutboundToken(p.Channel, outboundChannelMaxBytes, false)
	if !ok || ch == "" {
		return errors.New("outbound.send needs a valid channel")
	}
	target := CleanOutboundCanonicalTarget(p.Target)
	if target == "" {
		return errors.New("outbound.send needs a valid target")
	}
	resolvedTarget, ok := cleanOutboundToken(p.ResolvedTarget, outboundResolvedTargetMaxBytes, true)
	if !ok {
		return errors.New("outbound.send received an invalid resolved_target")
	}
	replyTo, ok := cleanOutboundToken(p.ReplyTo, outboundReplyToMaxBytes, false)
	if !ok {
		return errors.New("outbound.send received an invalid reply_to")
	}
	if p.ReplyInThread && replyTo == "" {
		return errors.New("outbound.send requires reply_to when reply_in_thread is set")
	}
	if strings.TrimSpace(p.Text) == "" || !utf8.ValidString(p.Text) || utf8.RuneCountInString(p.Text) > outboundTextMaxRunes {
		return errors.New("outbound.send needs valid non-empty text within the schema limit")
	}
	if len(p.Mentions) > outboundMentionsMaxItems {
		return errors.New("outbound.send exceeded maximum mentions")
	}
	p.RequestKey = reqKey
	p.OptionKey = optKey
	p.Channel = ch
	p.Target = target
	p.ResolvedTarget = resolvedTarget
	p.ReplyTo = replyTo
	return nil
}

// outboundRuns shares one outbound.send by request key. Confirmed deliveries
// (sent / already_delivered) are remembered (bounded by doneMost) and replayed
// as already_delivered on subsequent retries; failures and unknown outcomes are
// shared only with concurrent waiters and forgotten afterward.
type outboundRuns struct {
	mu    sync.Mutex
	runs  map[string]*outboundRun
	order []string
}

type outboundRun struct {
	done     chan struct{}
	finished bool
	res      OutboundSendResult
	err      error
}

func (w *outboundRuns) do(key string, run func() (OutboundSendResult, error)) (OutboundSendResult, error) {
	w.mu.Lock()
	if prev, ok := w.runs[key]; ok {
		alreadyFinished := prev.finished
		w.mu.Unlock()
		<-prev.done
		res := cloneOutboundSendResult(prev.res)
		if alreadyFinished && res.Outcome == connector.OutboundOutcomeSent {
			res.Outcome = connector.OutboundOutcomeAlreadyDelivered
		}
		return res, prev.err
	}
	if w.runs == nil {
		w.runs = map[string]*outboundRun{}
	}
	cur := &outboundRun{done: make(chan struct{})}
	w.runs[key] = cur
	w.mu.Unlock()

	completed := false
	defer func() {
		if completed {
			return
		}
		cur.res = OutboundSendResult{Outcome: connector.OutboundOutcomeUnknown}
		cur.err = errors.New("outbound send panicked")
		w.mu.Lock()
		cur.finished = true
		delete(w.runs, key)
		w.mu.Unlock()
		close(cur.done)
	}()

	res, err := run()
	cur.res = cloneOutboundSendResult(res)
	cur.err = err

	w.mu.Lock()
	cur.finished = true
	if err == nil && (cur.res.Outcome == connector.OutboundOutcomeSent || cur.res.Outcome == connector.OutboundOutcomeAlreadyDelivered) {
		w.order = append(w.order, key)
		if len(w.order) > doneMost {
			delete(w.runs, w.order[0])
			w.order = w.order[1:]
		}
	} else {
		delete(w.runs, key)
	}
	w.mu.Unlock()
	completed = true
	close(cur.done)
	return cloneOutboundSendResult(cur.res), cur.err
}

func cloneOutboundSendResult(in OutboundSendResult) OutboundSendResult {
	out := in
	if len(in.Target) > 0 {
		out.Target = maps.Clone(in.Target)
	}
	return out
}
