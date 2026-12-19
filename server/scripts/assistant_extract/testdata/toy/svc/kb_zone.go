package svc

// kbStamp is the zone and the first note, cut short: the rest of the package reads it.
func (s *Service) kbStamp() string { return clip(s.zoneName()+" "+s.kbSummary(), 12) }

// Notes is a method of the set exported already: the rest calls it through the component all the same.
func (s *Service) Notes() int { return len(s.kb.notes) }

// kbSorted reaches an exported Service method outside the set: its Host method keeps the name.
func (s *Service) kbSorted() string { return s.Sorted() }
