package turnresume

// PreToolDeny reports the deny reason for a tool call made by a fenced
// continuation process. The continuation mounts no tools; this hook is the
// second fence if profile settings re-enable one.
func PreToolDeny(d Deps, id string) (reason string, deny bool) {
	if _, disabled, _ := d.ProcState(id); disabled {
		return "This automatic continuation may only produce its final answer; tool execution is disabled.", true
	}
	return "", false
}
