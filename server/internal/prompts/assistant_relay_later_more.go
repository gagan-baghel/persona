package prompts

// RenderRelayLaterMore closes the index of quiet relays folded into one expandable event (#34743): how many more relays
// the event holds than the index could list.
func RenderRelayLaterMore(more int) string {
	return render("assistant/relay_later_more", more)
}
