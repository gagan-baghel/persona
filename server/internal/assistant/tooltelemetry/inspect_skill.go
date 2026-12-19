package tooltelemetry

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func (s Inventory) inspectSkill(ctx context.Context, machine string, in assistantwire.SkillInspectRequest) assistantwire.SkillInspection {
	unavailable := assistantwire.SkillInspection{Status: assistantwire.SkillInspectUnavailable, Files: []assistantwire.SkillInspectFile{}}
	offline := unavailable
	offline.Status = assistantwire.SkillInspectOffline
	if in.Scope == assistantwire.SkillInspectShared {
		machine = s.profile(ctx).MachineID
	}
	if machine == "" {
		return unavailable
	}
	d, ok := s.device(ctx, machine)
	if !ok || !d.Online {
		return offline
	}
	in.Cwd = s.cwd(d)
	if in.Cwd == "" {
		return unavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if in.Scope == assistantwire.SkillInspectCLI {
		params, err := s.skillDiscoveryParams(ctx, machine, "", in.Launcher)
		if err != nil {
			if errors.Is(err, apierr.ErrOffline) {
				return offline
			}
			return unavailable
		}
		in.Launcher, _ = params["launcher"].(string)
		in.ConfigDir, _ = params["config_dir"].(string)
		in.Owner, in.Machine = s.owner(), wireids.MachineID(machine)
	}
	var out assistantwire.SkillInspection
	if err := s.call(ctx, machine, assistantwire.DeviceSkillInspect, in, &out); err == nil && out.Status.Valid() {
		return out
	} else if errors.Is(err, apierr.ErrOffline) {
		return offline
	}
	return unavailable
}
