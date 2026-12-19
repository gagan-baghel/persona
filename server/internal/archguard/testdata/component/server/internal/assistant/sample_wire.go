package assistant

import (
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/sample"
)

// The sample component's side of the root package (internal/assistant/sample): what the component asks of the rest of
// the assistant, each method named in the component's own words and answered here. Nothing else of the component
// belongs in the root: its state and its behaviour are its own (docs/server/architecture.md "The assistant root
// package").

// sample is the Service's sample component (internal/assistant/sample). A Service gets it at its first use, a Service a
// test builds as a literal too.
func (s *Service) sample() *sample.Component {
	if c := s.sampleComponent.Load(); c != nil {
		return c
	}
	s.sampleComponent.CompareAndSwap(nil, sample.New(sampleHost{s, s}))
	return s.sampleComponent.Load()
}

// sampleHost is the sample component's Host: the Service it forwards to, held in a field (platform_host.go says why). A
// method the component asks for goes below, one line forwarding to h.s; the adapter never embeds *Service, which would
// make the compiler write it a wrapper for each of the Service's thousands of methods (#23973).
type sampleHost struct {
	platform.Base
	s *Service
}

var _ sample.Host = sampleHost{}
