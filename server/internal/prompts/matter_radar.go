package prompts

import (
	"strings"
	"time"
)

type MatterObservation struct {
	Kind, ID, Owner, Origin, Destination, Title, State, Reason string
	Since                                                      time.Time
}

type MatterRadar struct {
	Language                                         string
	Matters, Violations, Overdue, Jobs, Alerts       int
	PrivateViolations, PrivateOverdue, PrivateAlerts int
	Items                                            []MatterAlert
}
type MatterAlert struct {
	Kind, ID, Title, Owner, Destination, State, Reason string
	Minutes                                            int
}

func RenderMatterRadar(r MatterRadar, direct bool) string {
	if direct && r.Violations+r.Overdue+r.Alerts == 0 {
		return ""
	}
	for {
		text := strings.TrimSpace(render("assistant/matter_radar", r))
		if len(text) <= 1200 || len(r.Items) == 0 {
			return text
		}
		r.Items = r.Items[:len(r.Items)-1]
	}
}

func RenderMatterWake(language string, count int, escalated bool) string {
	return strings.TrimSpace(render("assistant/matter_wake", struct {
		Language  string
		Count     int
		Escalated bool
	}{language, count, escalated}))
}
