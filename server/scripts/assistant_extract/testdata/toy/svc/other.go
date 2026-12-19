package svc

import "strconv"

// Remember keeps a note.
func (s *Service) Remember(note string) { s.kbAdd(note) }

func (s *Service) recordingDays(n int) []string {
	var out []string
	for i := range n {
		out = append(out, "day"+strconv.Itoa(i))
	}
	return out
}

func days() string { return kbDays([]string{oneLine("a\nb")}) }

func notes(s *Service) int { return s.Notes() }

// harness embeds the Service, as the root's test harnesses do: what it reaches through it is rewritten too.
type harness struct{ *Service }

func (h harness) add() { h.kbAdd("from the harness") }

// Stamp is what the rest of the package reads of the set (export kbStamp Stamp).
func (s *Service) Stamp() string { return s.kbStamp() }

// entryLine reads fields of set types and calls a method of one: -export-members exports them.
func entryLine(e *kbEntry) string {
	e.mu.Lock()
	n := e.at + e.kbMeta.at + e.hidden
	e.mu.Unlock()
	return e.label() + " " + e.text + strconv.Itoa(n)
}

func newEntry() *kbEntry { return &kbEntry{text: "t", source: "s", kbMeta: kbMeta{at: 1}} }

func recordSeen(r kbRecord) int { return r.seen + r.Day.n }

func nextAt(s *Service) int { return s.kbMeta().at }

// Sorted is an exported Service method the set calls: the adapter's Sorted calls the Service's, not itself.
func (s *Service) Sorted() string { return "sorted" }
