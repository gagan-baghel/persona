package assistant

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/attentionmode"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The attention mode's side of the root package (#7891, #13503, internal/assistant/attentionmode): the Service field's
// type, the component on each use, the forwarders the rest of the package calls it by, and the Host it reaches the
// rest of the assistant through.

// attentionClock is the mode as last read, and what wakes attentionLoop: service.go's attention field, which the
// component reads and writes.
type attentionClock = attentionmode.Clock

// attentionMode is the Service's attention mode. It holds no state but the Service's attention field, so each use
// makes it on that field, on a Service a test builds as a literal too.
func (s *Service) attentionMode() *attentionmode.Component {
	return attentionmode.New(attentionmodeHost{s}, &s.attention)
}

// attentionNow is the mode in force now: normal once the stored one's time is over (notifygate_wire.go).
func (s *Service) attentionNow(ctx context.Context) assistantwire.Attention {
	return s.attentionMode().Now(ctx)
}

// attentionProfile is the mode for the profile the hub reads (profile.go).
func (s *Service) attentionProfile(ctx context.Context) *assistantwire.Attention {
	return s.attentionMode().Profile(ctx)
}

// attentionDefersQuestion: immersive mode is in force and task t's question, reported from machine/session, is not
// about the matter the user focuses on (agent_control.go). The component reads the two conversations of t it needs.
func (s *Service) attentionDefersQuestion(ctx context.Context, t Todo, machine, session string) bool {
	return s.attentionMode().DefersQuestion(ctx, t.Origin, supervisorOf(t), machine, session)
}

// attentionLoop ends a mode when its time is over (service_run.go).
func (s *Service) attentionLoop(ctx context.Context) { s.attentionMode().Loop(ctx) }

// attentionRoutes serves the mode's routes (service.go).
func (s *Service) attentionRoutes() { s.attentionMode().Routes() }

// attentionmodeHost is the attention mode's Host: the Service it forwards to, held in a field (platform_host.go says
// why).
type attentionmodeHost struct{ s *Service }

var _ attentionmode.Host = attentionmodeHost{}

func (h attentionmodeHost) Handle(pattern string, fn http.HandlerFunc) { h.s.handle(pattern, fn) }

func (h attentionmodeHost) Store() Store { return h.s.store() }

func (h attentionmodeHost) Logf(format string, args ...any) { h.s.logf(format, args...) }

func (h attentionmodeHost) PublishSoon() { h.s.publishSoon() }

func (h attentionmodeHost) SelfSpace(ctx context.Context, self string) (string, bool) {
	return h.s.selfSpace(ctx, self)
}

// SelfMachine is the machine id of the assistant's settings.
func (h attentionmodeHost) SelfMachine(ctx context.Context) string {
	return h.s.settings(ctx).MachineID
}

func (h attentionmodeHost) TrackKnown(ctx context.Context, slug string) bool {
	return h.s.trackKnown(ctx, slug)
}
