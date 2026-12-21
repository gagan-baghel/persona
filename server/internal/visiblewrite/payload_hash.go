package visiblewrite

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
)

const (
	// RendererVersionV1 identifies the canonical Phase 1 outbound renderer version bound into
	// payload hashes so renderer upgrades never silently invalidate frozen approved bytes.
	RendererVersionV1 = "v1"

	outboundPayloadHashVersion = "persona.outbound.v1"
	toolPayloadHashVersion     = "persona.tool.v1"

	maxJSONNumberLen = 128
	maxJSONNumberExp = 308
	maxJSONNestDepth = 128
)

// ErrPayloadHashMismatch reports that the approved payload hash and the actual dispatched payload
// hash did not match (or either hash was empty/malformed). Callers must fail closed and abort send.
var ErrPayloadHashMismatch = errors.New("visiblewrite: approved payload hash does not match sent payload")

type canonicalTargetWire struct {
	Channel       string `json:"channel"`
	Destination   string `json:"destination"`
	ReplyTo       string `json:"reply_to"`
	ReplyInThread bool   `json:"reply_in_thread"`
	Subject       string `json:"subject"`
	Sender        string `json:"sender"`
	AccountScope  string `json:"account_scope"`
}

type canonicalMentionWire struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	RawToken    string `json:"raw_token"`
}

type canonicalAttachmentWire struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	SHA256   string `json:"sha256"`
	MIMEType string `json:"mime_type"`
	URL      string `json:"url"`
}

type canonicalOutboundPayloadWire struct {
	Version         string                    `json:"v"`
	RendererVersion string                    `json:"renderer_version"`
	Channel         string                    `json:"channel"`
	Scope           string                    `json:"scope"`
	Target          canonicalTargetWire       `json:"target"`
	Body            string                    `json:"body"`
	Links           []string                  `json:"links"`
	Mentions        []canonicalMentionWire    `json:"mentions"`
	Attachments     []canonicalAttachmentWire `json:"attachments"`
	Changes         []string                  `json:"changes"`
}

type canonicalToolPayloadWire struct {
	Version         string              `json:"v"`
	RendererVersion string              `json:"renderer_version"`
	ToolName        string              `json:"tool_name"`
	Target          canonicalTargetWire `json:"target"`
	Args            any                 `json:"args"`
}

type canonicalToolRawPayloadWire struct {
	Version         string              `json:"v"`
	RendererVersion string              `json:"renderer_version"`
	ToolName        string              `json:"tool_name"`
	Target          canonicalTargetWire `json:"target"`
	RawArgs         string              `json:"raw_args"`
}

// CanonicalPayloadHash computes the deterministic SHA-256 (64 lowercase hex) digest of the exact
// outbound payload carried by env: renderer version, channel, privacy scope, target routing fields,
// LF-normalized body, sorted links, sorted mentions, sorted attachments, and exact-order LF-normalized changes.
func CanonicalPayloadHash(env Envelope) string {
	target := canonicalizeTarget(env.Target(), env.Channel())
	links := canonicalizeUniqueSortedStrings(env.Links())
	mentions := canonicalizeMentions(env.Mentions())
	attachments := canonicalizeAttachments(env.Attachments())
	changes := canonicalizeOrderedStrings(env.Changes())
	rendererVer := strings.TrimSpace(env.RendererVersion())
	if rendererVer == "" {
		rendererVer = RendererVersionV1
	}

	wire := canonicalOutboundPayloadWire{
		Version:         outboundPayloadHashVersion,
		RendererVersion: rendererVer,
		Channel:         env.Channel().String(),
		Scope:           env.Scope().String(),
		Target:          target,
		Body:            normalizeLF(env.Draft()),
		Links:           links,
		Mentions:        mentions,
		Attachments:     attachments,
		Changes:         changes,
	}
	return sha256CanonicalJSON(wire)
}

// CanonicalToolPayloadHash computes the deterministic SHA-256 (64 lowercase hex) digest of a tool
// write call over its renderer version, tool name, canonical target, and recursively key-sorted,
// LF-normalized args. Returns "" (failing closed in VerifyPayloadHash) if args contains
// unserializable values (such as NaN, Inf, non-JSON numbers, or functions).
func CanonicalToolPayloadHash(toolName string, args map[string]any, target PayloadTarget) string {
	var normArgs any
	if args == nil {
		normArgs = map[string]any{}
	} else {
		var err error
		normArgs, err = canonicalizeValue(args, 0)
		if err != nil {
			return ""
		}
	}
	wire := canonicalToolPayloadWire{
		Version:         toolPayloadHashVersion,
		RendererVersion: RendererVersionV1,
		ToolName:        strings.TrimSpace(toolName),
		Target:          canonicalizeTarget(target, target.Channel()),
		Args:            normArgs,
	}
	return sha256CanonicalJSON(wire)
}

// CanonicalToolRawJSONPayloadHash decodes rawArgs as canonical JSON (preserving integer precision,
// rejecting trailing garbage and duplicate object keys) and computes CanonicalToolPayloadHash when
// rawArgs is a clean JSON object (or empty/{}). For non-object, duplicate-key, trailing-garbage,
// or malformed JSON, it falls back to hashing the exact LF-normalized raw bytes deterministically
// so any byte-level drift is detected fail-closed.
func CanonicalToolRawJSONPayloadHash(toolName string, rawArgs []byte, target PayloadTarget) string {
	trimmed := bytes.TrimSpace(rawArgs)
	if len(trimmed) == 0 {
		return CanonicalToolPayloadHash(toolName, map[string]any{}, target)
	}
	if !hasDuplicateJSONObjectKeys(trimmed) {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		var decoded any
		if err := dec.Decode(&decoded); err == nil {
			var trailing any
			if errors.Is(dec.Decode(&trailing), io.EOF) {
				if obj, ok := decoded.(map[string]any); ok {
					if h := CanonicalToolPayloadHash(toolName, obj, target); h != "" {
						return h
					}
				} else if decoded == nil {
					return CanonicalToolPayloadHash(toolName, map[string]any{}, target)
				}
			}
		}
	}
	wire := canonicalToolRawPayloadWire{
		Version:         toolPayloadHashVersion,
		RendererVersion: RendererVersionV1,
		ToolName:        strings.TrimSpace(toolName),
		Target:          canonicalizeTarget(target, target.Channel()),
		RawArgs:         normalizeLF(string(trimmed)),
	}
	return sha256CanonicalJSON(wire)
}

// VerifyPayloadHash performs a fail-closed constant-time comparison between approvedHash and
// sentHash. Empty, non-64-hex, or mismatched hashes return ErrPayloadHashMismatch.
func VerifyPayloadHash(approvedHash, sentHash string) error {
	a := strings.ToLower(strings.TrimSpace(approvedHash))
	b := strings.ToLower(strings.TrimSpace(sentHash))
	if !isValidSHA256Hex(a) || !isValidSHA256Hex(b) {
		return ErrPayloadHashMismatch
	}
	if subtle.ConstantTimeCompare([]byte(a), []byte(b)) != 1 {
		return ErrPayloadHashMismatch
	}
	return nil
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func canonicalizeTarget(t PayloadTarget, fallbackChannel Channel) canonicalTargetWire {
	ch := t.Channel()
	if !ch.Valid() {
		ch = fallbackChannel
	}
	return canonicalTargetWire{
		Channel:       ch.String(),
		Destination:   normalizeLF(strings.TrimSpace(t.Destination())),
		ReplyTo:       normalizeLF(strings.TrimSpace(t.ReplyTo())),
		ReplyInThread: t.ReplyInThread(),
		Subject:       normalizeLF(strings.TrimSpace(t.Subject())),
		Sender:        normalizeLF(strings.TrimSpace(t.Sender())),
		AccountScope:  normalizeLF(strings.TrimSpace(t.AccountScope())),
	}
}

func canonicalizeUniqueSortedStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		norm := normalizeLF(strings.TrimSpace(s))
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	slices.Sort(out)
	return out
}

// canonicalizeOrderedStrings preserves exact order, duplicates, and leading/trailing whitespace,
// normalizing only CRLF/CR line endings to LF.
func canonicalizeOrderedStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = normalizeLF(s)
	}
	return out
}

func canonicalizeMentions(in []MentionRef) []canonicalMentionWire {
	if len(in) == 0 {
		return []canonicalMentionWire{}
	}
	out := make([]canonicalMentionWire, 0, len(in))
	seen := make(map[canonicalMentionWire]struct{}, len(in))
	for _, m := range in {
		if !m.Valid() {
			continue
		}
		item := canonicalMentionWire{
			ID:          normalizeLF(strings.TrimSpace(m.ID())),
			DisplayName: normalizeLF(strings.TrimSpace(m.DisplayName())),
			RawToken:    normalizeLF(strings.TrimSpace(m.RawToken())),
		}
		if _, dup := seen[item]; dup {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b canonicalMentionWire) int {
		if c := cmp.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.DisplayName, b.DisplayName); c != 0 {
			return c
		}
		return cmp.Compare(a.RawToken, b.RawToken)
	})
	return out
}

func canonicalizeAttachments(in []AttachmentRef) []canonicalAttachmentWire {
	if len(in) == 0 {
		return []canonicalAttachmentWire{}
	}
	out := make([]canonicalAttachmentWire, 0, len(in))
	seen := make(map[canonicalAttachmentWire]struct{}, len(in))
	for _, a := range in {
		if !a.Valid() {
			continue
		}
		item := canonicalAttachmentWire{
			ID:       normalizeLF(strings.TrimSpace(a.ID())),
			Name:     normalizeLF(strings.TrimSpace(a.Name())),
			SHA256:   strings.ToLower(strings.TrimSpace(a.SHA256())),
			MIMEType: normalizeLF(strings.TrimSpace(a.MIMEType())),
			URL:      normalizeLF(strings.TrimSpace(a.URL())),
		}
		if _, dup := seen[item]; dup {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b canonicalAttachmentWire) int {
		if c := cmp.Compare(a.SHA256, b.SHA256); c != 0 {
			return c
		}
		if c := cmp.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		if c := cmp.Compare(a.MIMEType, b.MIMEType); c != 0 {
			return c
		}
		return cmp.Compare(a.URL, b.URL)
	})
	return out
}

var errInvalidCanonicalValue = errors.New("visiblewrite: unserializable canonical value")

func canonicalizeValue(v any, depth int) (any, error) {
	if depth > maxJSONNestDepth {
		return nil, errInvalidCanonicalValue
	}
	switch x := v.(type) {
	case nil:
		return nil, nil
	case bool:
		return x, nil
	case string:
		return normalizeLF(x), nil
	case json.Number:
		return canonicalizeJSONNumber(x)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, errInvalidCanonicalValue
		}
		return canonicalizeJSONNumber(json.Number(strconv.FormatFloat(x, 'g', -1, 64)))
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, errInvalidCanonicalValue
		}
		return canonicalizeJSONNumber(json.Number(strconv.FormatFloat(f, 'g', -1, 32)))
	case map[string]any:
		if x == nil {
			return nil, nil
		}
		out := make(map[string]any, len(x))
		for k, val := range x {
			cv, err := canonicalizeValue(val, depth+1)
			if err != nil {
				return nil, err
			}
			out[k] = cv
		}
		return out, nil
	case []any:
		if x == nil {
			return nil, nil
		}
		out := make([]any, len(x))
		for i, elem := range x {
			cv, err := canonicalizeValue(elem, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = cv
		}
		return out, nil
	case []string:
		if x == nil {
			return nil, nil
		}
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = normalizeLF(elem)
		}
		return out, nil
	default:
		// Normalize arbitrary JSON-serializable Go values via JSON round-trip using json.Number.
		// Unserializable values (func, chan, NaN, Inf, malformed json.RawMessage) fail closed.
		raw, err := marshalCompactNoEscape(x)
		if err != nil {
			return nil, err
		}
		if hasDuplicateJSONObjectKeys(raw) {
			return nil, errInvalidCanonicalValue
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var decoded any
		if err := dec.Decode(&decoded); err != nil {
			return nil, err
		}
		var trailing any
		if !errors.Is(dec.Decode(&trailing), io.EOF) {
			return nil, errInvalidCanonicalValue
		}
		switch d := decoded.(type) {
		case nil:
			return nil, nil
		case bool:
			return d, nil
		case json.Number:
			return canonicalizeJSONNumber(d)
		case map[string]any, []any, string:
			return canonicalizeValue(d, depth+1)
		default:
			return nil, errInvalidCanonicalValue
		}
	}
}

// canonicalizeJSONNumber enforces strict bounded RFC 8259 JSON number grammar and normalizes
// equivalent numeric spellings (e.g. "1.0", "1e0", "1" -> "1"; "1.50", "15e-1" -> "1.5"; "-0.0" -> "0")
// in bounded O(n) time without unbounded bignum expansion.
func canonicalizeJSONNumber(n json.Number) (json.Number, error) {
	raw := string(n)
	if len(raw) == 0 || len(raw) > maxJSONNumberLen {
		return "", errInvalidCanonicalValue
	}
	neg, digits, scale, ok := parseRFC8259Number(raw)
	if !ok {
		return "", errInvalidCanonicalValue
	}
	// Strip leading zeros from digits.
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		return json.Number("0"), nil
	}
	// Strip trailing zeros from digits, adjusting scale (value = digits * 10^scale).
	trimmed := strings.TrimRight(digits, "0")
	scale += len(digits) - len(trimmed)
	digits = trimmed

	// Effective scientific exponent: d0.d1... * 10^sciExp.
	sciExp := scale + len(digits) - 1
	if sciExp > maxJSONNumberExp || sciExp < -maxJSONNumberExp {
		return "", errInvalidCanonicalValue
	}

	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	// Render plain decimal when compact (no huge zero padding), else canonical scientific notation.
	if scale >= 0 && scale <= 20 {
		b.WriteString(digits)
		b.WriteString(strings.Repeat("0", scale))
		return json.Number(b.String()), nil
	}
	if scale < 0 && sciExp >= -6 && sciExp <= 20 {
		dotPos := len(digits) + scale
		if dotPos > 0 {
			b.WriteString(digits[:dotPos])
			b.WriteByte('.')
			b.WriteString(digits[dotPos:])
		} else {
			b.WriteString("0.")
			b.WriteString(strings.Repeat("0", -dotPos))
			b.WriteString(digits)
		}
		return json.Number(b.String()), nil
	}
	// Canonical scientific notation: d(.rest)?e[+-]exp
	b.WriteByte(digits[0])
	if len(digits) > 1 {
		b.WriteByte('.')
		b.WriteString(digits[1:])
	}
	b.WriteByte('e')
	if sciExp >= 0 {
		b.WriteByte('+')
	}
	b.WriteString(strconv.Itoa(sciExp))
	return json.Number(b.String()), nil
}

// parseRFC8259Number validates RFC 8259 number grammar and returns (neg, mantissaDigits, scale, ok)
// such that value == (-1 if neg) * int(mantissaDigits) * 10^scale.
func parseRFC8259Number(s string) (neg bool, digits string, scale int, ok bool) {
	i := 0
	n := len(s)
	if i < n && s[i] == '-' {
		neg = true
		i++
	}
	if i >= n {
		return false, "", 0, false
	}
	intStart := i
	if s[i] == '0' {
		i++
		if i < n && s[i] >= '0' && s[i] <= '9' {
			return false, "", 0, false // leading zero forbidden in RFC 8259
		}
	} else if s[i] >= '1' && s[i] <= '9' {
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return false, "", 0, false
	}
	intPart := s[intStart:i]

	var fracPart string
	if i < n && s[i] == '.' {
		i++
		fracStart := i
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == fracStart {
			return false, "", 0, false // trailing dot with no fraction digits
		}
		fracPart = s[fracStart:i]
	}

	expVal := 0
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		i++
		expNeg := false
		if i < n && (s[i] == '+' || s[i] == '-') {
			expNeg = s[i] == '-'
			i++
		}
		expStart := i
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == expStart {
			return false, "", 0, false
		}
		// Bound exponent parsing cleanly to avoid integer overflow.
		expDigits := strings.TrimLeft(s[expStart:i], "0")
		if len(expDigits) > 4 {
			return false, "", 0, false
		}
		if expDigits != "" {
			parsed, err := strconv.Atoi(expDigits)
			if err != nil {
				return false, "", 0, false
			}
			expVal = parsed
		}
		if expNeg {
			expVal = -expVal
		}
	}
	if i != n {
		return false, "", 0, false
	}
	return neg, intPart + fracPart, expVal - len(fracPart), true
}

// hasDuplicateJSONObjectKeys reports whether raw contains duplicate keys in any JSON object.
func hasDuplicateJSONObjectKeys(raw []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return scanJSONValueForDuplicateKeys(dec, 0)
}

func scanJSONValueForDuplicateKeys(dec *json.Decoder, depth int) bool {
	if depth > maxJSONNestDepth {
		return true
	}
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return false
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return false
			}
			key, ok := keyTok.(string)
			if !ok {
				return false
			}
			if _, dup := seen[key]; dup {
				return true
			}
			seen[key] = struct{}{}
			if scanJSONValueForDuplicateKeys(dec, depth+1) {
				return true
			}
		}
		_, _ = dec.Token() // closing '}'
	case '[':
		for dec.More() {
			if scanJSONValueForDuplicateKeys(dec, depth+1) {
				return true
			}
		}
		_, _ = dec.Token() // closing ']'
	}
	return false
}

func sha256CanonicalJSON(v any) string {
	raw, err := marshalCompactNoEscape(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func marshalCompactNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
