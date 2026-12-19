package assistant

import (
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistant/ownerpreempt"
	"github.com/nwverse/persona/server/internal/proto"
)

// The owner's message preempts a background round (#4926): the state machine and its marks live in the ownerpreempt
// component; this file is the root's thin Service wiring (the working-session lookup and the log line stay here).
// The Service field keeps its type name via alias so service.go's struct field and every call site are unchanged.
type preemptBook = ownerpreempt.Book

const (
	backgroundRoundStartWait = ownerpreempt.StartWait
	roundNotice              = ownerpreempt.NoticeKind
)

type roundStart = ownerpreempt.RoundStart

// roundStarting reads the assistant.send p to machine before it is sent: its conversation is working right after.
func (s *Service) roundStarting(machine string, p map[string]any, kind string) *roundStart {
	id, _ := p["session_id"].(string)
	return ownerpreempt.NewRoundStart(id, kind, id != "" && s.seenWorking(machine, id))
}

// roundStartSent records the accepted send's effect on the preempt mark (service.go's send path).
func (s *Service) roundStartSent(r *roundStart, res json.RawMessage) { r.Sent(&s.preempt, res) }

// roundsSeen takes a node's session list (setSessions).
func (s *Service) roundsSeen(list []proto.Session) { s.preempt.RoundsSeen(list) }

func (s *Service) isBackgroundRound(id string) bool { return s.preempt.IsBackgroundRound(id) }

func (s *Service) ownerPreempts(id string) bool {
	preempt, kind := s.preempt.OwnerPreempt(id)
	if preempt {
		s.logf("assistant: the owner's message reaches %s on a round a %s message started: it moves foreground work to the background if a command still runs there (a node or Claude Code too old for it leaves the message for the next tool boundary)", short(id), kind)
	}
	return preempt
}

func (s *Service) ownerSent(id string) { s.preempt.OwnerSent(id) }

// seenWorking: machine's last session list showed conversation id working.
func (s *Service) seenWorking(machine, id string) bool {
	if s.devs != nil {
		machine = s.devs.Canonical(machine)
	}
	return s.fleetPrevious(machine)[id].Status == proto.StatusWorking
}
