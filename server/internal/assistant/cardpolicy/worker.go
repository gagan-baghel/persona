package cardpolicy

// DirectWorker identifies a new assignment made inside a leader session. A
// standing-authorization hold has a parent too, but resumes an existing to-do.
func DirectWorker(leader bool, parent, reuse, continues, bound string) bool {
	return leader && parent != "" && reuse == "" && continues == "" && bound == ""
}
