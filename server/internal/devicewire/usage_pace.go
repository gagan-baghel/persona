package devicewire

// UsagePace is today's tokens against the usual day (#21788, the web's Resources page, on the machines' hourly usage
// in internal/devices): the average of the days before today in the user's zone (devices' usagePaceDays), up to this
// time of day and whole, and by the hour on the clock. Every kind of token, as today's tokens.
type UsagePace struct {
	Today      int64 `json:"today"`        // today's tokens so far
	UsualByNow int64 `json:"usual_by_now"` // the days before's average up to this time of day
	UsualDay   int64 `json:"usual_day"`    // the days before's average whole day
	Projected  int64 `json:"projected"`    // today's, and the days before's average after this time of day
	Days       int   `json:"days"`         // the days the average is over
	// UsualHours: the days before's average in each hour on the clock, 0 to 23 (an hour a clock change repeats adds
	// to its hour; one it skips has nothing), to draw the usual day.
	UsualHours []int64 `json:"usual_hours"`
}
