package localext

// CallerRoot is one process record that may own an MCP caller cwd: its
// resolved assistant session key and launch directory. Its fields stay private
// so the library package adds no exported-field record.
type CallerRoot struct {
	session string
	cwd     string
}

// NewCallerRoot records one process's session key and launch directory.
func NewCallerRoot(session, cwd string) CallerRoot { return CallerRoot{session: session, cwd: cwd} }

// Session is the process record's assistant session key.
func (r CallerRoot) Session() string { return r.session }

// Cwd is the process record's launch directory.
func (r CallerRoot) Cwd() string { return r.cwd }

// ResolveCallerCwd walks a process lineage from the connecting PID outward and
// returns the launch directory of the first recorded ancestor that belongs to
// the given session. A nested conversation must not borrow its parent's
// directory, so a recorded ancestor of another session ends the search with an
// empty result. The session canonicalization is injected by the node root.
func ResolveCallerCwd(pids []int, roots map[int]CallerRoot, session string, canonical func(string) string) string {
	if session == "" {
		return ""
	}
	for _, pid := range pids {
		p, ok := roots[pid]
		if !ok {
			continue
		}
		if canonical(p.Session()) == session {
			return p.Cwd()
		}
		return ""
	}
	return ""
}
