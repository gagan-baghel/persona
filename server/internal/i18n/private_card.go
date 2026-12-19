package i18n

// PrivateCardReminder is the push that stands in for a card with visual evidence on a hub that cannot show it: a
// reply reminder in the owner's locale ("" or unknown: the default). assistantwire.Notification.ForContextViewHub
// takes it as its reminder, so the contract package does not localize text itself.
func PrivateCardReminder(locale string) (title, body string) {
	l := Lang(locale).Or(Default)
	return T(l, "push.assistant_asks"), T(l, "push.private_card")
}
