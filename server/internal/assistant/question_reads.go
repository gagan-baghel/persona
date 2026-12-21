package assistant

import (
	"github.com/nwverse/persona/server/internal/assistant/cardanswer"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/questionreads"
)

var errInvalidQuestionCancel = cardanswer.ErrInvalidQuestionCancel

// The question rail's read marks' side of the root package (#7891, #13021, internal/assistant/questionreads): the
// component on each use, whose routes service.go's New binds through questionReadRoutes, and the Host it reaches the
// rest of the assistant through.

// questionReads is the Service's question read marks (internal/assistant/questionreads). They hold no state of their
// own (the marks are rows), so each use makes them on the Service, a Service a test builds as a literal too.
func (s *Service) questionReads() *questionreads.Component {
	return questionreads.New(questionreadsHost{s, s, s})
}

// questionReadRoutes serves the read marks' routes (service.go).
func (s *Service) questionReadRoutes() { s.questionReads().Routes() }

// questionreadsHost is the read marks' Host: the Service it forwards to, held in a field (platform_host.go says why).
// It reads the Service's fleet when a route asks, never when the component is made: tests set the fleet up after New.
type questionreadsHost struct {
	platform.Base
	platform.Routes
	s *Service
}

var _ questionreads.Host = questionreadsHost{}

func (h questionreadsHost) FleetMachine(id string) (string, bool) {
	m, ok := h.s.fleetMachine(id)
	return m.ID, ok
}
