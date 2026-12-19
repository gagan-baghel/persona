package assistant

// normalizedCardLinks reuses visual evidence's URL, label, deduplication and size policy.
// Explicit labeled links come first; a distinct legacy URL remains available as well.
func normalizedCardLinks(legacy string, links []visualLink) []visualLink {
	all := append([]visualLink(nil), links...)
	if legacy != "" {
		all = append(all, visualLink{URL: legacy})
	}
	view := (&visualEvidence{Links: all}).ToTodoView()
	if view == nil {
		return nil
	}
	return view.Links
}
