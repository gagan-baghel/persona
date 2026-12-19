package svc

import (
	"encoding/xml"
	"sync"
)

// kbEntry is a note and where it came from. The rest of the package reads its fields and calls its method: with
// -export-members they are exported, and a field gets `json:"-"`, as no encoder saw it while it was unexported.
type kbEntry struct {
	// text is the note.
	text   string
	source string `toy:"src"`
	mu     sync.Mutex
	kbMeta     // the rest names the type, so the move exports it, and the field named after it
	hidden int `json:"-"`
}

type kbMeta struct{ at int }

// Card is exported with an exported field already: the domain count carries it from the root.
type Card struct{ Title string }

// label is the entry on one line.
func (e *kbEntry) label() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.source + ": " + e.text
}

// age is the set's own: it stays unexported, and it reads the embedded field by its name, which follows its type's.
func (e *kbEntry) age() int { return e.kbMeta.at }

// kbRecord is encoded as XML here: what the rest reads of it, and of the kbDay it holds, keeps out of that encoding
// too.
type kbRecord struct {
	XMLName xml.Name `xml:"record"`
	Note    string   `xml:"note"`
	Day     kbDay    `xml:"day"`
	seen    int
}

type kbDay struct{ n int }

func kbRecordXML(r kbRecord) string {
	b, _ := xml.Marshal(r)
	return string(b)
}

// kbMeta is the next note's meta. Moved, it is a Component method, which may share a name with the package's type
// kbMeta: both are exported as Meta.
func (s *Service) kbMeta() kbMeta { return kbMeta{at: len(s.kb.notes)} }
