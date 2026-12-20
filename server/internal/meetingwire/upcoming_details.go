package meetingwire

import "time"

// UpcomingEvent extends MeetingOccurrence on GET /api/v1/meetings/upcoming with optional
// location and attendee display names from Occurrence.
type UpcomingEvent struct {
	MeetingOccurrence
	Location  string   `json:"location,omitempty"`
	Attendees []string `json:"attendees,omitempty"`
}

// UpcomingResponse is GET /api/v1/meetings/upcoming's wire response including optional
// location and attendee details per event.
type UpcomingResponse struct {
	Providers []MeetingProviderStatus `json:"providers"`
	Events    []UpcomingEvent         `json:"events"`
	Until     time.Time               `json:"until"`
}
