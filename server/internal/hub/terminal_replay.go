package hub

// Status values for terminalReplayReply.Status on the wire.
const (
	terminalReplayCaughtUp = "caught_up"
	terminalReplayRebuild  = "full_rebuild"
	terminalReplayGone     = "watch_gone"
)

type terminalReplayReply struct {
	Type      string      `json:"type"`
	MachineID string      `json:"machine_id"`
	SessionID string      `json:"session_id"`
	RequestID string      `json:"request_id,omitempty"`
	Status    string      `json:"status"`
	Epoch     string      `json:"epoch,omitempty"`
	EndSeq    int         `json:"end_seq"`
	Frames    []termFrame `json:"frames"`
}

// terminalReplay snapshots the kept frames in the lock that orders live output.
func (h *Hub) terminalReplay(c *client, asked, session, requestID, epoch string, after int) {
	if len(requestID) > 128 {
		return
	}
	reply := terminalReplayReply{Type: "terminal_replay", MachineID: asked, SessionID: session,
		RequestID: requestID, Status: terminalReplayGone, Frames: []termFrame{}}
	if !terminalLocalOutputEnabled() || !h.terminalSocketActive(c) {
		c.sendTerm(reply)
		return
	}
	m := h.localMachine(asked)
	if m == nil {
		c.sendTerm(reply)
		return
	}
	t := &h.terms
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.relays[[2]string{m.cfg.ID, session}]
	if r != nil && !r.fitted {
		if _, subscribed := r.subs[c][asked]; subscribed {
			reply.fill(r, epoch, after)
		}
	}
	c.sendTerm(reply)
}

func (reply *terminalReplayReply) fill(r *termRelay, epoch string, after int) {
	if len(r.frames) == 0 || !r.frames[0].Full || r.frames[0].Seq < 1 {
		return
	}
	first := r.frames[0].Seq
	for i, f := range r.frames {
		if f.Seq != first+i {
			return
		}
	}
	reply.Epoch, reply.EndSeq = r.epoch, r.frames[len(r.frames)-1].Seq
	if epoch == r.epoch && after >= first-1 && after <= reply.EndSeq {
		reply.Status = terminalReplayCaughtUp
		reply.Frames = r.frames[after-first+1:]
		return
	}
	reply.Status, reply.Frames = terminalReplayRebuild, r.frames
}
