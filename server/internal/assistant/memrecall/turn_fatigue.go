package memrecall

import (
	"container/list"
	"crypto/sha256"
	"os"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
)

const (
	turnFatigueCoolTurns  = 2
	turnFatigueMaxEntries = 64
)

// turnFatigueEnabled resolves the saved owner control, or keeps both legacy gates default-off when none is saved.
func turnFatigueEnabled(getenv func(string) string) bool {
	legacy := memorycontrols.ParseLegacyEnv(getenv).RepeatMemoryCooldown()
	return memorycontrols.RepeatMemoryCooldownEnabled(legacy)
}

type turnFatigueKey struct {
	session  string
	entryID  string
	textHash [sha256.Size]byte
}

type turnFatigueQuery struct {
	exact [sha256.Size]byte
	terms map[[sha256.Size]byte]struct{}
}

type turnFatigueEntry struct {
	eligibleGen uint64
	elem        *list.Element
}

// turnFatigueCooler is one session's memory-only bounded entry LRU. The outer
// TurnRecallLedger bounds session count and sessionSlot.mu guards this state.
// Keys and context retain hashes only, never a memory body or the raw query.
type turnFatigueCooler struct {
	session  string
	gen      uint64
	project  [sha256.Size]byte
	query    turnFatigueQuery
	entries  map[turnFatigueKey]*turnFatigueEntry
	entryLRU *list.List
}

func newTurnFatigueQuery(raw string) turnFatigueQuery {
	norm := defaultNormText(raw)
	q := turnFatigueQuery{exact: sha256.Sum256([]byte(norm)), terms: make(map[[sha256.Size]byte]struct{})}
	for _, term := range strings.FieldsFunc(norm, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}) {
		q.terms[sha256.Sum256([]byte(term))] = struct{}{}
	}
	return q
}

func similarTurnFatigueQuery(a, b turnFatigueQuery) bool {
	if a.exact == b.exact {
		return true
	}
	if len(a.terms) == 0 || len(b.terms) == 0 {
		return false
	}
	intersection := 0
	for term := range a.terms {
		if _, ok := b.terms[term]; ok {
			intersection++
		}
	}
	union := len(a.terms) + len(b.terms) - intersection
	return intersection*4 >= union*3
}

func newTurnFatigueKey(session, id, normText string) (turnFatigueKey, bool) {
	normText = defaultNormText(normText)
	id = strings.TrimSpace(id)
	if id == "" && normText == "" {
		return turnFatigueKey{}, false
	}
	return turnFatigueKey{session: session, entryID: id, textHash: sha256.Sum256([]byte(normText))}, true
}

func (f *turnFatigueCooler) clearEntries() {
	f.entries = make(map[turnFatigueKey]*turnFatigueEntry)
	f.entryLRU = list.New()
}

func (f *turnFatigueCooler) removeEntry(entry *turnFatigueEntry) {
	key := entry.elem.Value.(turnFatigueKey)
	delete(f.entries, key)
	f.entryLRU.Remove(entry.elem)
}

func (f *turnFatigueCooler) beginTurn(session, cwd, query string, gen uint64) {
	project := sha256.Sum256([]byte(defaultNormText(cwd)))
	q := newTurnFatigueQuery(query)
	if gen != f.gen+1 || f.project != project || !similarTurnFatigueQuery(f.query, q) {
		f.clearEntries()
	}
	if f.entries == nil {
		f.clearEntries()
	}
	f.session, f.gen, f.project, f.query = session, gen, project, q
	for _, entry := range f.entries {
		if entry.eligibleGen <= gen {
			f.removeEntry(entry)
		}
	}
}

func (f *turnFatigueCooler) suppressed(id, normText string, gen uint64) bool {
	key, ok := newTurnFatigueKey(f.session, id, normText)
	if !ok || f.gen != gen {
		return false
	}
	entry := f.entries[key]
	if entry == nil {
		return false
	}
	if entry.eligibleGen <= gen {
		f.removeEntry(entry)
		return false
	}
	f.entryLRU.MoveToFront(entry.elem)
	return true
}

func (f *turnFatigueCooler) commit(id, normText string, gen uint64) {
	key, ok := newTurnFatigueKey(f.session, id, normText)
	if !ok || f.gen != gen {
		return
	}
	if entry := f.entries[key]; entry != nil {
		entry.eligibleGen = gen + turnFatigueCoolTurns + 1
		f.entryLRU.MoveToFront(entry.elem)
		return
	}
	for len(f.entries) >= turnFatigueMaxEntries {
		f.removeEntry(f.entries[f.entryLRU.Back().Value.(turnFatigueKey)])
	}
	entry := &turnFatigueEntry{eligibleGen: gen + turnFatigueCoolTurns + 1}
	entry.elem = f.entryLRU.PushFront(key)
	f.entries[key] = entry
}

// explicitTurnFatigueSubjectOK reports whether raw is a high-discriminability
// subject that is not a generic entity stopword or common function word.
func explicitTurnFatigueSubjectOK(raw string) (norm string, ascii bool, ok bool) {
	norm, ascii, ok = HighDiscriminabilitySubject(raw)
	if !ok || shortFunctionWords[norm] {
		return "", false, false
	}
	if ascii {
		hasSpecific := false
		for _, word := range strings.Fields(norm) {
			if !EntityStopwords[word] && !shortFunctionWords[word] {
				hasSpecific = true
				break
			}
		}
		if !hasSpecific {
			return "", false, false
		}
	}
	return norm, ascii, true
}

func explicitTurnFatigueMatch(queryLower, subject string) bool {
	norm, ascii, ok := explicitTurnFatigueSubjectOK(subject)
	if !ok {
		return false
	}
	if ascii {
		if MatchASCIIWholeWord(queryLower, norm) {
			return true
		}
		if slash := strings.LastIndexByte(norm, '/'); slash >= 0 && slash+1 < len(norm) {
			if repo, repoASCII, repoOK := explicitTurnFatigueSubjectOK(norm[slash+1:]); repoOK && repoASCII {
				return MatchASCIIWholeWord(queryLower, repo)
			}
		}
		return false
	}
	return strings.Contains(queryLower, norm)
}

// explicitTurnFatigueMention reports whether query explicitly names the entry's
// high-discriminability ID or one of its curated subject tags. Arbitrary memory
// body words are excluded so common prose terms cannot defeat turn cooling; no
// entry text or subject is retained after this check.
func explicitTurnFatigueMention(query, id string, subjects []string) bool {
	query = defaultNormText(query)
	if query == "" {
		return false
	}
	trimmedID := strings.TrimSpace(id)
	seen := make(map[string]bool, 2+len(subjects))
	check := func(raw string) bool {
		subject := strings.TrimFunc(strings.TrimSpace(raw), func(r rune) bool {
			return unicode.IsPunct(r) || r == '`'
		})
		if subject == "" {
			return false
		}
		key := strings.ToLower(subject)
		if seen[key] {
			return false
		}
		seen[key] = true
		return explicitTurnFatigueMatch(query, subject)
	}
	if check(trimmedID) {
		return true
	}
	if stripped := strings.TrimPrefix(trimmedID, memoryExtensionIDPrefix); stripped != trimmedID && check(stripped) {
		return true
	}
	for _, subject := range subjects {
		if check(subject) {
			return true
		}
	}
	return false
}

func beginTurnFatigue(session string, slot *sessionSlot) {
	if !turnFatigueEnabled(os.Getenv) {
		slot.fatigue = turnFatigueCooler{}
		return
	}
	slot.fatigue.beginTurn(session, slot.turnCwd, slot.turnQuery, slot.turnGen)
}

func turnFatigueSuppressed(slot *sessionSlot, id, normText string, subjects []string) bool {
	return turnFatigueEnabled(os.Getenv) && !explicitTurnFatigueMention(slot.turnQuery, id, subjects) &&
		slot.fatigue.suppressed(id, normText, slot.turnGen)
}

func turnFatigueCommit(slot *sessionSlot, id, normText string) {
	if turnFatigueEnabled(os.Getenv) {
		slot.fatigue.commit(id, normText, slot.turnGen)
	}
}
