package extension

// downgrade15 clears UI v15 fields while preserving the underlying sections, components, edges, and table rows.
func downgrade15(v *View) {
	for name, page := range v.Pages {
		downgrade15(&page)
		v.Pages[name] = page
	}
	for i := range v.Sections {
		section := &v.Sections[i]
		section.Visible = nil
		for j := range section.Items {
			item := &section.Items[j]
			item.Visible = nil
			item.Steps = nil
			item.Sortable = false
			item.CellStyles = nil
			for k := range item.Edges {
				item.Edges[k].Label = ""
				item.Edges[k].Tone = ""
			}
		}
	}
}
