package durablehistory

// searchKey is one conversation as durable history keys it: the machine and the session. It has the shape of the root
// package's searchKey (searchindex_wire.go), which keyed the book before it moved here.
type searchKey struct{ machine, session string }

// intValue is *p, or zero for nil (the root package's intValue, durablehistory_wire.go).
func intValue(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
