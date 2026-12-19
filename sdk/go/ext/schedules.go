package ext

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/sdk/go/wire"
)

// ScheduleRunner runs one occurrence of a declared schedule job (#13402). The extension manager calls it for each
// due occurrence through schedule.run, bounded by the host's call timeout (30 seconds, or 2 minutes for connector
// extensions): do bounded work and return promptly.
//
// p.Run is the occurrence's identity, for example "20261205T070000Z-3fa9c1". A durable job's retry dispatches the
// same run id with a higher p.Attempt (at most 3 attempts), so make the effect idempotent on p.Run. Return
// wire.ScheduleRunResult{} (the reserved empty result) on success. Return an *Error with a stable code when the run
// failed and the host should keep only that code; any other error is recorded as an interrupted run.
type ScheduleRunner func(ctx context.Context, hub *Hub, p wire.ScheduleRunParams) (wire.ScheduleRunResult, error)

// runSchedule dispatches schedule.run to the program's handler for the call's contribution id. Any other
// schedule.* method is unknown to this SDK.
func (s *server) runSchedule(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if method != "run" {
		return nil, UnknownMethod("schedule." + method)
	}
	var p wire.ScheduleRunParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, &Error{Code: "invalid", Message: err.Error()}
	}
	run := s.prog.Schedules[p.Contribution.String()]
	if run == nil {
		return nil, NoContribution(p.Contribution.String())
	}
	return run(ctx, s.hub, p)
}
