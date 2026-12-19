package assistantwire

// The weekly review's routes (docs/assistant/weekly-review.md, #19125). The manager serves stored reviews in both
// module states. Preparing, meeting actions and settings require the module. The bodies use the generated
// WeeklyReview* types (weekly_review_gen.go, schema/wire/weekly-review.schema.json).
const (
	// WeeklyReviewsRoute lists the kept reviews (WeeklyReviewList).
	WeeklyReviewsRoute = "GET /api/v1/weekly-reviews"
	// WeeklyReviewRoute is one review (WeeklyReview).
	WeeklyReviewRoute = "GET /api/v1/weekly-reviews/{id}"
	// WeeklyReviewStartRoute prepares the current week's review now and answers it as preparing (WeeklyReview).
	WeeklyReviewStartRoute = "POST /api/v1/weekly-reviews"
	// WeeklyReviewMeetingRoute takes the owner's pick for a review's meeting (WeeklyReviewMeetingPick) and answers the
	// review (WeeklyReview); #19126.
	WeeklyReviewMeetingRoute = "POST /api/v1/weekly-reviews/{id}/meeting"
	// WeeklyReviewSettingsRoute and WeeklyReviewSettingsPutRoute read and change the module's settings
	// (WeeklyReviewSettings).
	WeeklyReviewSettingsRoute    = "GET /api/v1/weekly-review/settings"
	WeeklyReviewSettingsPutRoute = "PUT /api/v1/weekly-review/settings"
)

func init() {
	Routes = append(Routes, WeeklyReviewsRoute, WeeklyReviewRoute, WeeklyReviewStartRoute, WeeklyReviewMeetingRoute,
		WeeklyReviewSettingsRoute, WeeklyReviewSettingsPutRoute)
}
