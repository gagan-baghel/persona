package proto

// FeatureExtensionNotifyCategories is advertised in the hello and /health feature lists when the hub enforces alert
// categories on POST /api/v1/notify (#13402): an extension's declared notification_categories are resolved against
// its manager's report — a missing category is 400 category_required, an unknown id is 400 unknown_category, a
// switched-off category is answered {sent:false, reason:"muted"}, and the category's priority is the default
// push_level; the push and WebSocket extension_notification payload carries category so clients can route it (Android
// channels). Clients show the Settings › Notifications "Extension alerts" section only when this flag is present and
// the category list is non-empty (docs/extensions/extensions.md "Notification categories (#13402)").
const FeatureExtensionNotifyCategories = "extension_notify_categories"

func init() { Features = append(Features, FeatureExtensionNotifyCategories) }
