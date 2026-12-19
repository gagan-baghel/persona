package sysmon

import (
	"time"

	"github.com/nwverse/persona/server/internal/extsignal"
	"github.com/nwverse/persona/server/internal/proto"
)

// attachExternal appends the optional node-local admission signals to a regular resource sample. All file I/O stays
// on the node; an absent or invalid configuration leaves the field nil for Hub fail-open compatibility.
func attachExternal(s *proto.MetricSample, now time.Time) {
	s.External = extsignal.SampleFromEnvironment(now)
}
