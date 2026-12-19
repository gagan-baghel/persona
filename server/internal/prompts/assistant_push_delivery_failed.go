package prompts

// PushDeliveryFailed tells the originating conversation that a notify_user push was not accepted by any device,
// naming the notification, its excerpt, and the sanitized failure reason so the conversation can reach the owner
// another way. Language is the owner's (answerLanguage: "" Chinese, "English", "日本語").
type PushDeliveryFailed struct {
	Language       string
	NotificationID string
	Title          string
	BodyExcerpt    string
	Outcome        string
	Reason         string
	FallbackFailed bool
	FallbackReason string
}

func RenderPushDeliveryFailed(d PushDeliveryFailed) string {
	return render("assistant/push_delivery_failed", d)
}
