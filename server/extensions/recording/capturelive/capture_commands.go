package capturelive

import (
	"net/http"
	"time"
)

// handleStop implements POST /capture/recordings/{id}/stop.
func (s *Service) handleStop(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, codeInvalidRequest, "method not allowed")
		return
	}
	if s.rejectIfQuiescing(w) {
		return
	}
	release, err := s.admit(KindLark, id)
	if err != nil {
		writeWireError(w, err)
		return
	}
	defer release()

	s.recMu.Lock()
	st := s.recs[id]
	if st == nil {
		s.recMu.Unlock()
		// The Core client falls back to registered wait stoppers on
		// not_found; this server has no wait registry, so 404 is the
		// authoritative answer and the client performs its fallback.
		writeError(w, http.StatusNotFound, codeNotFound, "no recording")
		return
	}
	already := st.stopped || st.complete
	st.stopped = true
	st.complete = true
	if st.endedAt.IsZero() {
		st.endedAt = time.Now().UTC()
	}
	st.updatedAt = time.Now().UTC()
	s.recMu.Unlock()

	state := "ended"
	if !already && s.hasActiveFeed(id) {
		// A live feed still finishing may end itself; the projection reports
		// stopping only when a feed is attached. The Core End path waits for
		// the final lines, so the common answer is ended.
		state = "stopping"
	}
	writeJSON(w, http.StatusOK, stopResponse{State: state})
}

// handleAttendance implements PUT .../attendance.
func (s *Service) handleAttendance(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, codeInvalidRequest, "method not allowed")
		return
	}
	if s.rejectIfQuiescing(w) {
		return
	}
	var req attendanceRequest
	if err := decodeJSON(w, r, &req, s.jsonLimit()); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "bad request body")
		return
	}
	s.recMu.Lock()
	st := s.getLocked(id, true, time.Now().UTC())
	st.attendance = req.Attendance
	st.updatedAt = time.Now().UTC()
	s.recMu.Unlock()
	writeJSON(w, http.StatusOK, okResponse{OK: true})
}

// handlePageToken implements PUT .../page-token.
func (s *Service) handlePageToken(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, codeInvalidRequest, "method not allowed")
		return
	}
	if s.rejectIfQuiescing(w) {
		return
	}
	var req pageTokenRequest
	if err := decodeJSON(w, r, &req, s.jsonLimit()); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "bad request body")
		return
	}
	s.recMu.Lock()
	st := s.getLocked(id, true, time.Now().UTC())
	st.capture.PageToken = req.PageToken
	st.updatedAt = time.Now().UTC()
	s.recMu.Unlock()
	writeJSON(w, http.StatusOK, okResponse{OK: true})
}

// handleCard implements PUT .../card.
func (s *Service) handleCard(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, codeInvalidRequest, "method not allowed")
		return
	}
	if s.rejectIfQuiescing(w) {
		return
	}
	var req cardRequest
	if err := decodeJSON(w, r, &req, s.jsonLimit()); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "bad request body")
		return
	}
	s.recMu.Lock()
	st := s.getLocked(id, true, time.Now().UTC())
	st.cardMessageID = req.MessageID
	st.cardChatID = req.ChatID
	st.capture.CardMessageID = req.MessageID
	st.capture.CardChatID = req.ChatID
	st.updatedAt = time.Now().UTC()
	s.recMu.Unlock()
	writeJSON(w, http.StatusOK, okResponse{OK: true})
}

// handleLive implements POST .../live (append live segments).
func (s *Service) handleLive(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, codeInvalidRequest, "method not allowed")
		return
	}
	if s.rejectIfQuiescing(w) {
		return
	}
	var req appendLiveRequest
	if err := decodeJSON(w, r, &req, s.jsonLimit()); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "bad request body")
		return
	}
	if req.From < 0 {
		writeError(w, http.StatusBadRequest, codeBadAudio, "from must be non-negative")
		return
	}
	s.recMu.Lock()
	st := s.getLocked(id, true, time.Now().UTC())
	if req.From > len(st.live) {
		// Gap fill: the Core live append is positional; accept and extend.
		for len(st.live) < req.From {
			st.live = append(st.live, liveSegment{})
		}
	}
	if req.From == len(st.live) {
		st.live = append(st.live, req.Segs...)
	} else {
		for i, sg := range req.Segs {
			pos := req.From + i
			if pos < len(st.live) {
				st.live[pos] = sg
			} else {
				st.live = append(st.live, sg)
			}
		}
	}
	st.liveNext = len(st.live)
	st.updatedAt = time.Now().UTC()
	next := st.liveNext
	s.recMu.Unlock()
	writeJSON(w, http.StatusOK, appendLiveResponse{Next: next})
}
