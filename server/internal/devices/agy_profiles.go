package devices

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func (d *Devices) agyProfiles(w http.ResponseWriter, r *http.Request, m *Machine) {
	var change assistantwire.AgyProfileChange
	method := assistantwire.AgyProfilesListRPC
	switch r.Method {
	case http.MethodPost, http.MethodPatch:
		method = assistantwire.AgyProfilesPatchRPC
		if r.Method == http.MethodPost {
			method = assistantwire.AgyProfilesAddRPC
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&change) != nil || decoder.Decode(new(any)) != io.EOF {
			writeErrCode(w, http.StatusBadRequest, "invalid_request", errors.New("Invalid Antigravity profile request."))
			return
		}
	case http.MethodDelete:
		method = assistantwire.AgyProfilesDeleteRPC
		change.ID = proto.AgyProfileID(r.URL.Query().Get("id"))
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var view assistantwire.AgyProfiles
	if err := m.call(ctx, method, change, &view); err != nil {
		writeAgyProfilesError(w, err)
		return
	}
	counts := make(map[string]int)
	for _, sess := range m.sessionsWhere(proto.ActiveAgySession) {
		counts[sess.Launcher]++
	}
	addAgyProfileUsage(view.Profiles, d.UsageAccounts(ctx), m.cfg.ID)
	for i := range view.Profiles {
		count := counts[view.Profiles[i].Launcher]
		view.Profiles[i].ActiveSessions = &count
	}
	writeJSON(w, view)
}

func writeAgyProfilesError(w http.ResponseWriter, err error) {
	var re *rpc.Error
	if errors.As(err, &re) {
		if strings.HasPrefix(re.Message, "unknown method") {
			writeErrCode(w, http.StatusConflict, proto.CodeNodeOutdated, errors.New("Update this computer to manage Antigravity profiles."))
			return
		}
		switch re.Code {
		case "invalid_request", "confirmation_required":
			writeErrCode(w, http.StatusBadRequest, re.Code, errors.New(re.Message))
			return
		case "already_exists":
			writeErrCode(w, http.StatusConflict, re.Code, errors.New(re.Message))
			return
		case "not_found":
			writeErrCode(w, http.StatusNotFound, re.Code, errors.New(re.Message))
			return
		}
	}
	apierr.Call(w, err)
}

func addAgyProfileUsage(profiles []assistantwire.AgyProfileView, accounts []proto.UsageAccount, machine string) {
	byOrigin := make(map[string][]proto.UsageAccount)
	now := time.Now()
	for _, account := range accounts {
		if account.Provider != "antigravity" {
			continue
		}
		for _, reading := range account.LocalReadings {
			origin := reading.Origin
			if reading.CodexAccountKey != "" && strings.HasPrefix(origin, machine+"/source/runtime:") {
				origin = strings.TrimSuffix(origin, ":"+reading.CodexAccountKey)
			}
			byOrigin[origin] = append(byOrigin[origin], reading)
		}
	}
	for i := range profiles {
		profile := &profiles[i]
		source := "runtime:agy"
		if profile.ID != "" {
			source = proto.AgyProfileUsageSource(profile.ID)
		}
		for _, account := range byOrigin[machine+"/source/"+source] {
			if account.Stale || !account.Local || account.StaleAt != nil && !account.StaleAt.After(now) {
				continue
			}
			for _, window := range account.Windows {
				if window.WindowMinutes != 300 && window.Label != "5h" {
					continue
				}
				if window.ResetsAt != nil && !window.ResetsAt.After(now) {
					continue
				}
				used := window.UsedPercent
				switch account.AntigravityQuotaScope(window) {
				case "gemini":
					if profile.Gemini5h == nil || used > *profile.Gemini5h {
						profile.Gemini5h = &used
					}
				case "claude/gpt":
					if profile.ClaudeGPT5h == nil || used > *profile.ClaudeGPT5h {
						profile.ClaudeGPT5h = &used
					}
				}
			}
		}
	}
}
