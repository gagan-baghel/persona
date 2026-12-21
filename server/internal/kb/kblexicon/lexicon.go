// Package kblexicon holds the optional bilingual alias and domain vocabulary shared by knowledge-base search and
// listing. It depends only on the standard library.
//
//persona:layer library
package kblexicon

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// ReloadInterval bounds stat checks for an unchanged loader.
	ReloadInterval = 5 * time.Second
	// MaxEquivalentClasses bounds the accepted equivalent groups.
	MaxEquivalentClasses = 2000
	// MaxEquivalentsPerClass bounds one group's entries.
	MaxEquivalentsPerClass = 12
	// MaxDomains bounds the accepted domain definitions.
	MaxDomains = 64
	// MaxExpansionTerms is the number of alternative terms returned for one query word.
	MaxExpansionTerms = 3

	maxLexiconBytes = 1 << 20
)

// fileWire is the on-disk .lexicon.json shape. Its fields stay private to the decoder's wire type.
type fileWire struct {
	Version     int          `json:"version"`
	Equivalents [][]string   `json:"equivalents,omitempty"`
	Domains     []domainWire `json:"domains,omitempty"`
}

type domainWire struct {
	ID    string   `json:"id"`
	Names []string `json:"names,omitempty"`
	Terms []string `json:"terms,omitempty"`
}

// Domain maps one stable identifier to display names and classification terms.
type Domain struct {
	id       string
	names    []string
	terms    []string
	allTerms []domainTerm
}

type domainTerm struct {
	text string
	key  string
	name bool
}

// Lexicon is an immutable snapshot. Callers must not mutate the slices returned by its accessors.
type Lexicon struct {
	classes        [][]string
	classByKey     map[string]int
	domains        []Domain
	duplicateTerms int
}

// Loader atomically switches between lexicon snapshots. A fresh snapshot needs only an atomic load; a stat and any
// parsing happen under a mutex at most once per ReloadInterval.
type Loader struct {
	path string
	logf func(string, ...any)
	now  func() time.Time
	ttl  time.Duration

	current   atomic.Pointer[Lexicon]
	checkedAt atomic.Int64 // Unix nanoseconds
	refreshMu sync.Mutex
	modTime   time.Time
	size      int64
	haveStat  bool
	lastWarn  string
}

// NewLoader returns a loader for path. An empty path disables file loading and leaves only built-in defaults.
func NewLoader(path string, logf func(string, ...any)) *Loader {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	l := &Loader{path: path, logf: logf, now: time.Now, ttl: ReloadInterval}
	l.current.Store(Builtin())
	return l
}

// Get returns the current snapshot, checking the file at most once per TTL.
func (l *Loader) Get() *Lexicon {
	if l == nil {
		return Builtin()
	}
	now := l.now()
	if l.fresh(now) {
		return l.current.Load()
	}
	l.refreshMu.Lock()
	defer l.refreshMu.Unlock()
	now = l.now()
	if !l.fresh(now) {
		l.reloadLocked(false)
		l.checkedAt.Store(now.UnixNano())
	}
	return l.current.Load()
}

func (l *Loader) fresh(now time.Time) bool {
	last := l.checkedAt.Load()
	return last != 0 && now.Sub(time.Unix(0, last)) < l.ttl
}

// Reload forces a stat/read and returns the resulting snapshot. It is intended for explicit reloads and tests.
func (l *Loader) Reload() *Lexicon {
	if l == nil {
		return Builtin()
	}
	l.refreshMu.Lock()
	defer l.refreshMu.Unlock()
	l.reloadLocked(true)
	l.checkedAt.Store(l.now().UnixNano())
	return l.current.Load()
}

func (l *Loader) reloadLocked(force bool) {
	if l.path == "" {
		return
	}
	info, err := os.Stat(l.path)
	if err != nil {
		l.haveStat = false
		l.modTime = time.Time{}
		l.size = 0
		l.warn("unavailable", "kb lexicon: using empty aliases: %v", err)
		l.current.Store(Builtin())
		return
	}
	if !info.Mode().IsRegular() {
		l.warn("not-regular", "kb lexicon: using empty aliases: %s is not a regular file", l.path)
		l.current.Store(Builtin())
		return
	}
	if !force && l.haveStat && info.ModTime().Equal(l.modTime) && info.Size() == l.size {
		l.lastWarn = ""
		return
	}
	l.modTime, l.size, l.haveStat = info.ModTime(), info.Size(), true
	snapshot, err := readFile(l.path)
	if err != nil {
		l.warn("invalid:"+info.ModTime().String(), "kb lexicon: using empty aliases: %v", err)
		l.current.Store(Builtin())
		return
	}
	l.lastWarn = ""
	l.current.Store(snapshot)
	if snapshot.duplicateTerms > 0 {
		l.warn("duplicates:"+info.ModTime().String(), "kb lexicon: %d normalized term(s) appear in more than one equivalence group; keeping the first", snapshot.duplicateTerms)
	}
}

func (l *Loader) warn(key, format string, args ...any) {
	if l.lastWarn == key {
		return
	}
	l.lastWarn = key
	l.logf(format, args...)
}

func readFile(path string) (*Lexicon, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxLexiconBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxLexiconBytes {
		return nil, fmt.Errorf("lexicon exceeds %d bytes", maxLexiconBytes)
	}
	var file fileWire
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, err
	}
	if file.Version != 0 && file.Version != 1 {
		return nil, fmt.Errorf("unsupported lexicon version %d", file.Version)
	}
	domains := make([]Domain, 0, len(file.Domains))
	for _, domain := range file.Domains {
		domains = append(domains, newDomain(domain.ID, domain.Names, domain.Terms))
	}
	return buildLexicon(file.Equivalents, domains), nil
}

// buildLexicon validates and caps decoded input. Oversized lists are truncated in declaration order.
func buildLexicon(equivalents [][]string, domains []Domain) *Lexicon {
	l := &Lexicon{classByKey: make(map[string]int)}
	for _, group := range equivalents {
		if len(l.classes) == MaxEquivalentClasses {
			break
		}
		seen := make(map[string]bool)
		terms := make([]string, 0, min(len(group), MaxEquivalentsPerClass))
		for _, term := range group {
			term = strings.TrimSpace(term)
			key := NormName(term)
			if !usableKey(key) || seen[key] {
				continue
			}
			if len(terms) == MaxEquivalentsPerClass {
				break
			}
			seen[key] = true
			if _, duplicate := l.classByKey[key]; duplicate {
				// Keep the first class and do not leave the duplicate in this later class: expanding another
				// term here must not suggest a term owned by a different equivalence class.
				l.duplicateTerms++
				continue
			}
			terms = append(terms, term)
		}
		if len(terms) < 2 {
			continue
		}
		class := len(l.classes)
		l.classes = append(l.classes, terms)
		for _, term := range terms {
			l.classByKey[NormName(term)] = class
		}
	}
	for _, domain := range domains {
		if len(l.domains) == MaxDomains {
			break
		}
		if domain.id == "" {
			continue
		}
		l.domains = append(l.domains, domain)
	}
	return l
}

func newDomain(id string, names, terms []string) Domain {
	d := Domain{id: strings.TrimSpace(id), names: cleanTerms(names), terms: cleanTerms(terms)}
	d.allTerms = make([]domainTerm, 0, len(d.names)+len(d.terms))
	for _, name := range d.names {
		d.allTerms = append(d.allTerms, domainTerm{text: foldText(name), key: NormName(name), name: true})
	}
	for _, term := range d.terms {
		d.allTerms = append(d.allTerms, domainTerm{text: foldText(term), key: NormName(term)})
	}
	return d
}

// ID is the stable domain identifier.
func (d Domain) ID() string { return d.id }

func cleanTerms(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool)
	for _, term := range in {
		term = strings.TrimSpace(term)
		key := NormName(term)
		if !usableKey(key) || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, term)
	}
	return out
}

// Builtin returns the vocabulary that is not user-configurable.
func Builtin() *Lexicon {
	return &Lexicon{classByKey: make(map[string]int)}
}

// Equivalents returns up to limit alternative spellings in the query term's equivalence class. The queried spelling
// and duplicates are omitted. limit is clamped to MaxExpansionTerms; non-positive values use the maximum.
func (l *Lexicon) Equivalents(term string, limit ...int) []string {
	if l == nil {
		return nil
	}
	key := NormName(term)
	class, ok := l.classByKey[key]
	if !ok {
		return nil
	}
	n := MaxExpansionTerms
	if len(limit) > 0 && limit[0] > 0 {
		n = min(n, limit[0])
	}
	out := make([]string, 0, n)
	seen := map[string]bool{key: true}
	for _, candidate := range l.classes[class] {
		k := NormName(candidate)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, candidate)
		if len(out) == n {
			break
		}
	}
	return out
}

// Domains returns the configured domains in declaration order.
func (l *Lexicon) Domains() []Domain {
	if l == nil {
		return nil
	}
	return l.domains
}

// MatchAncestor reports whether an ancestor name or alias identifies a configured domain.
func (l *Lexicon) MatchAncestor(name string, aliases []string) (Domain, bool) {
	best, score := -1, 0
	for i := range l.domains {
		n := scoreDomain(&l.domains[i], name, aliases, "")
		if n > score {
			best, score = i, n
		}
	}
	if best < 0 || score < 2 {
		return Domain{}, false
	}
	return l.domains[best], true
}

// ClassifyTopic scores a topic's name, aliases and note against domain terms. A term in the name/aliases is enough;
// a note-only match needs at least two distinct terms. Ties keep declaration order.
func (l *Lexicon) ClassifyTopic(name string, aliases []string, note string) (Domain, bool) {
	best, score := -1, 0
	for i := range l.domains {
		n := scoreDomain(&l.domains[i], name, aliases, note)
		if n > score {
			best, score = i, n
		}
	}
	if best < 0 || score < 2 {
		return Domain{}, false
	}
	return l.domains[best], true
}

func scoreDomain(d *Domain, name string, aliases []string, note string) int {
	score := 0
	nameKey, nameText := NormName(name), foldText(name)
	for _, term := range d.allTerms {
		switch {
		case term.key != "" && term.key == nameKey:
			if term.name {
				score += 4
			} else {
				score += 3
			}
		case term.text != "" && containsFolded(nameText, term.text):
			if term.name {
				score += 3
			} else {
				score += 2
			}
		}
	}
	for _, alias := range aliases {
		aliasKey, aliasText := NormName(alias), foldText(alias)
		for _, term := range d.allTerms {
			switch {
			case term.key != "" && term.key == aliasKey:
				score += 2
			case term.text != "" && containsFolded(aliasText, term.text):
				score++
			}
		}
	}
	if note != "" {
		noteText := foldText(note)
		for _, term := range d.allTerms {
			if term.text != "" && containsFolded(noteText, term.text) {
				score++
			}
		}
	}
	return score
}

// DisplayName picks a name by the requested language prefix, falling back to the first configured name and then the
// stable domain ID.
func (d Domain) DisplayName(lang string) string {
	lang = strings.ToLower(lang)
	for _, name := range d.names {
		switch {
		case strings.HasPrefix(lang, "zh") && hasHan(name):
			return name
		case strings.HasPrefix(lang, "ja") && hasKana(name):
			return name
		case strings.HasPrefix(lang, "en") && hasLatin(name):
			return name
		}
	}
	if len(d.names) > 0 {
		return d.names[0]
	}
	return d.id
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func hasKana(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			return true
		}
	}
	return false
}

func hasLatin(s string) bool {
	for _, r := range s {
		if r < 128 && unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// FoldWidth folds full-width ASCII and the ideographic space to their ordinary ASCII forms.
func FoldWidth(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '　':
			r = ' '
		case r >= '！' && r <= '～':
			r -= 0xFEE0
		}
		b.WriteRune(r)
	}
	return b.String()
}

func foldText(s string) string { return strings.ToLower(FoldWidth(s)) }

func usableKey(key string) bool {
	n := utf8.RuneCountInString(key)
	if n < 2 {
		return false
	}
	if n < 3 {
		latin := true
		for _, r := range key {
			if r >= utf8.RuneSelf || !unicode.IsLetter(r) {
				latin = false
				break
			}
		}
		if latin {
			return false
		}
	}
	return true
}

// ContainsFolded reports whether folded text contains folded term. Latin matches must end at non-word boundaries, so
// ALP does not match alpine or scalp; CJK terms keep ordinary substring matching.
func ContainsFolded(text, term string) bool { return containsFolded(text, term) }

func containsFolded(text, term string) bool {
	if term == "" {
		return false
	}
	for _, r := range term {
		if r >= utf8.RuneSelf {
			return strings.Contains(text, term)
		}
	}
	for offset := 0; offset < len(text); {
		i := strings.Index(text[offset:], term)
		if i < 0 {
			return false
		}
		start, end := offset+i, offset+i+len(term)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if !wordRune(before) && !wordRune(after) {
			return true
		}
		offset = start + 1
	}
	return false
}

func wordRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_'
}

// NormName is the lexicon's stable key normalization: width folding, Unicode lower case, letters and numbers only.
// It matches the knowledge-base name normalization and then folds full-width forms.
func NormName(s string) string {
	s = foldText(s)
	runes := make([]rune, 0, len([]rune(s)))
	separator := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			if separator && len(runes) > 0 {
				runes = append(runes, '-')
			}
			runes = append(runes, r)
			separator = false
			continue
		}
		if len(runes) > 0 {
			separator = true
		}
	}
	if len(runes) > 40 {
		runes = runes[:40]
	}
	var b strings.Builder
	b.Grow(len(runes))
	for _, r := range runes {
		if r != '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// IsCasualTag reports whether a chat tag marks casual conversation.
func IsCasualTag(tag string) bool {
	tag = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "#")))
	switch tag {
	case "闲聊", "小聊", "杂谈", "水群", "吹水", "八卦",
		"casual", "small talk", "smalltalk", "banter", "off-topic", "offtopic", "chit-chat", "chitchat",
		"雑談":
		return true
	}
	return false
}

var genericWords = map[string]bool{"项目": true, "方案": true, "需求": true, "支持": true, "优化": true, "改版": true, "上线": true,
	"迭代": true, "联调": true, "接入": true, "agent": true, "ai": true, "the": true, "and": true}

// IsGenericWord reports whether a project-name word is too common to distinguish projects.
func IsGenericWord(word string) bool { return genericWords[word] }
