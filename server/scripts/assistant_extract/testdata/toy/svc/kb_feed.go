package svc

// kbFeed holds the Service: it becomes the component, and what it reaches through it goes through the Host.
type kbFeed struct{ s *Service }

func (f kbFeed) next() string {
	f.s.logf("kb: feed of %d", len(f.s.kb.notes))
	return f.s.kbSummary() + f.s.recordingDays(1)[0]
}

func (s *Service) kbFeedNext() string { return kbFeed{s: s}.next() }
