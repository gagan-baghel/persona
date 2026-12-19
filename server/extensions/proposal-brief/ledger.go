package proposalbrief

// Anonymous document-write ledger for the document surface.
//
// The Core implementation persists a rotating JSONL ledger with account and
// privacy-scope isolation. The extension boundary is narrower: outbound.observe
// already arrives with a non-reversible account hash and an opaque doc_ref, so
// this ledger keeps only anonymous document keys, write counts and the last
// write timestamp in a bounded process-local map. It never retains raw URLs,
// tokens, titles or document prose.
//
// The reference normalization below is the faithful, zero-RPC migration of
// Core's NormalizeDocKey/ExtractDocRefKeys logic: Feishu/Lark web and
// open-apis routes, common cloud-document hosts and generic /docs/ paths.

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// docKeyHashHexLen is the first 32 lowercase hex chars of SHA-256.
	docKeyHashHexLen = 32
	// docLedgerMaxEntries bounds distinct anonymous document keys.
	docLedgerMaxEntries = 4096
)

// HashDocKey32 returns the first 32 lowercase hex chars of SHA-256 of the
// normalized document key, or "" when the input cannot be normalized. This is
// byte-identical to Core's HashDocKey32 so hashes produced by the Core hook
// shadow match the extension ledger keys.
func HashDocKey32(rawDocKey string) string {
	norm := NormalizeDocKey(rawDocKey)
	if norm == "" {
		return ""
	}
	return hash32(norm)
}

func hash32(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:docKeyHashHexLen]
}

// NormalizeDocKey normalizes a document URL or canonical doc reference into a
// deterministic query/fragment-free key:
//   - Feishu/Lark /docx/<token>, /docs/<token>, /wiki/<token> URLs normalize to
//     feishu:docx/<token>, feishu:docs/<token>, or feishu:wiki/<token>;
//   - existing canonical feishu:<kind>/<token> keys are preserved;
//   - other http(s) URLs normalize to url:<lower-host><clean-path>.
func NormalizeDocKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "feishu:") {
		rest := strings.TrimPrefix(s, "feishu:")
		kind, token, ok := strings.Cut(rest, "/")
		kind = strings.ToLower(strings.TrimSpace(kind))
		token = cleanDocToken(token)
		if ok && token != "" && (kind == "docx" || kind == "docs" || kind == "wiki") {
			return "feishu:" + kind + "/" + token
		}
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	cleanPath := strings.TrimRight(u.Path, "/")
	if isLarkDocHost(host) {
		if kind, token, ok := extractFeishuPathDocToken(cleanPath); ok {
			return "feishu:" + kind + "/" + token
		}
	}
	if cleanPath == "" {
		cleanPath = "/"
	}
	return "url:" + host + cleanPath
}

func isLarkDocHost(host string) bool {
	return host == "feishu.cn" || strings.HasSuffix(host, ".feishu.cn") ||
		host == "larksuite.com" || strings.HasSuffix(host, ".larksuite.com") ||
		host == "larkoffice.com" || strings.HasSuffix(host, ".larkoffice.com")
}

func extractFeishuPathDocToken(cleanPath string) (kind, token string, ok bool) {
	segs := strings.FieldsFunc(cleanPath, func(r rune) bool { return r == '/' })
	if len(segs) < 2 {
		return "", "", false
	}
	if strings.EqualFold(segs[0], "open-apis") {
		if len(segs) >= 5 && strings.EqualFold(segs[1], "docx") && strings.EqualFold(segs[3], "documents") {
			if !isLarkDocReservedSegment(segs[4]) {
				if tok := cleanDocToken(segs[4]); tok != "" {
					return "docx", tok, true
				}
			}
			return "", "", false
		}
		if len(segs) >= 5 && strings.EqualFold(segs[1], "doc") && strings.EqualFold(segs[3], "documents") {
			if !isLarkDocReservedSegment(segs[4]) {
				if tok := cleanDocToken(segs[4]); tok != "" {
					return "docs", tok, true
				}
			}
			return "", "", false
		}
		if len(segs) >= 4 && strings.EqualFold(segs[1], "doc") {
			if !isLarkDocReservedSegment(segs[3]) {
				if tok := cleanDocToken(segs[3]); tok != "" {
					return "docs", tok, true
				}
			}
		}
		return "", "", false
	}
	first := strings.ToLower(segs[0])
	switch first {
	case "docx", "docs", "wiki":
		if !isLarkDocReservedSegment(segs[1]) {
			if tok := cleanDocToken(segs[1]); tok != "" {
				return first, tok, true
			}
		}
	case "doc":
		if !isLarkDocReservedSegment(segs[1]) {
			if tok := cleanDocToken(segs[1]); tok != "" {
				return "docs", tok, true
			}
		}
	}
	return "", "", false
}

func cleanDocToken(raw string) string {
	tok := strings.TrimSpace(raw)
	if tok == "" || len(tok) > 128 {
		return ""
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return ""
		}
	}
	return tok
}

func isLarkDocReservedSegment(seg string) bool {
	switch strings.ToLower(strings.TrimSpace(seg)) {
	case "v1", "v2", "v3", "v4",
		"space", "spaces", "settings", "blocks", "create", "documents",
		"convert", "nodes", "get_node", "edit", "new", "list", "search",
		"batch_update", "content", "meta", "raw_content":
		return true
	}
	return false
}

// ExtractDocRefKeys deterministically extracts normalized document keys from
// http(s) URLs in text with zero network RPCs.
func ExtractDocRefKeys(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var out []string
	seen := make(map[string]struct{})
	n := len(text)
	for i := 0; i < n; {
		if (i == 0 || !isASCIIAlphaByte(text[i-1])) &&
			((n-i >= 8 && strings.EqualFold(text[i:i+8], "https://")) ||
				(n-i >= 7 && strings.EqualFold(text[i:i+7], "http://"))) {
			start := i
			for i < n {
				r, sz := utf8.DecodeRuneInString(text[i:])
				if isDocURLTerminator(r) {
					break
				}
				i += sz
			}
			rawURL := strings.TrimRight(text[start:i], ".,;:!?)")
			if isLikelyDocURL(rawURL) {
				if key := NormalizeDocKey(rawURL); key != "" {
					if _, dup := seen[key]; !dup {
						seen[key] = struct{}{}
						out = append(out, key)
					}
				}
			}
			continue
		}
		i++
	}
	return out
}

func isASCIIAlphaByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isDocURLTerminator(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '<', '>', '"', '\'', ')', ']', '}', '`',
		'。', '，', '、', '；', '：', '！', '？', '（', '）', '【', '】', '《', '》', '「', '」':
		return true
	}
	return false
}

func isLikelyDocURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	lowPath := strings.ToLower(u.Path)
	if isLarkDocHost(host) {
		_, _, ok := extractFeishuPathDocToken(strings.TrimRight(u.Path, "/"))
		return ok
	}
	if host == "docs.google.com" ||
		host == "notion.so" || strings.HasSuffix(host, ".notion.so") ||
		host == "notion.site" || strings.HasSuffix(host, ".notion.site") {
		return true
	}
	for _, seg := range []string{"/docx/", "/docs/", "/doc/", "/wiki/", "/document/", "/documents/", "/proposal/", "/proposals/", "/spec/", "/specs/"} {
		if strings.Contains(lowPath, seg) {
			return true
		}
	}
	return false
}

// anonymousDocRefKey maps an inbound DocRef to the ledger's stable anonymous
// key. A 32-hex reference is already a Core hash and is used as-is; a raw URL
// or canonical key is normalized then hashed; any other opaque token is hashed.
func anonymousDocRefKey(ref string) string {
	s := strings.TrimSpace(ref)
	if s == "" {
		return ""
	}
	if isLowerHexOfLen(s, docKeyHashHexLen) {
		return s
	}
	if norm := NormalizeDocKey(s); norm != "" {
		return hash32(norm)
	}
	// Any other opaque token is still reduced to an anonymous hash so the raw
	// reference never survives in the ledger.
	return hash32(s)
}

func isLowerHexOfLen(s string, want int) bool {
	if len(s) != want {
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

// docWriteEntry is one bounded ledger row. Only anonymous data: a count and a
// timestamp, never the reference itself in raw form.
type docWriteEntry struct {
	count         int64
	lastWrittenAt time.Time
}

// writeLedger is the bounded, process-local anonymous document-write ledger.
type writeLedger struct {
	mu      sync.Mutex
	now     func() time.Time
	maxCap  int
	entries map[string]docWriteEntry
	order   []string
	total   int64
}

func newWriteLedger(now func() time.Time) *writeLedger {
	if now == nil {
		now = time.Now
	}
	return &writeLedger{
		now:     now,
		maxCap:  docLedgerMaxEntries,
		entries: make(map[string]docWriteEntry),
	}
}

// Record adds one observed write for a raw or opaque document reference. The
// total always advances; distinct keys are bounded with FIFO eviction.
func (l *writeLedger) Record(ref string, at time.Time) string {
	key := anonymousDocRefKey(ref)
	if key == "" {
		return ""
	}
	if at.IsZero() {
		at = l.now()
	}
	at = at.UTC()

	l.mu.Lock()
	defer l.mu.Unlock()
	l.total++
	if e, ok := l.entries[key]; ok {
		e.count++
		if at.After(e.lastWrittenAt) {
			e.lastWrittenAt = at
		}
		l.entries[key] = e
		return key
	}
	if len(l.order) >= l.maxCap {
		evict := l.order[0]
		l.order = l.order[1:]
		delete(l.entries, evict)
	}
	l.order = append(l.order, key)
	l.entries[key] = docWriteEntry{count: 1, lastWrittenAt: at}
	return key
}

// Lookup returns the latest write timestamp and count for a reference.
func (l *writeLedger) Lookup(ref string) (at time.Time, count int64, ok bool) {
	key := anonymousDocRefKey(ref)
	if key == "" {
		return time.Time{}, 0, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok {
		return time.Time{}, 0, false
	}
	return e.lastWrittenAt, e.count, true
}

// LookupNormalized resolves a canonical NormalizeDocKey result (as extracted
// from document text) against the ledger keyed by the same hash. The argument is
// already normalized to a "feishu:..." or "url:..." key, so it must be hashed
// directly with hash32, exactly as the write path hashes NormalizeDocKey's
// result. Running it through HashDocKey32 would normalize a second time:
// NormalizeDocKey only accepts http(s) URLs and "feishu:" keys, so a "url:" key
// normalizes to "" and every Notion/Google Docs/generic /docs/ reference would
// miss the ledger.
func (l *writeLedger) LookupNormalized(normalizedKey string) (time.Time, int64, bool) {
	if normalizedKey == "" {
		return time.Time{}, 0, false
	}
	return l.Lookup(hash32(normalizedKey))
}

func (l *writeLedger) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}

func (l *writeLedger) Total() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.total
}

// snapshotCounts returns a copy of key->count for tests/telemetry.
func (l *writeLedger) snapshotCounts() map[string]int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]int64, len(l.entries))
	for k, e := range l.entries {
		out[k] = e.count
	}
	return out
}
