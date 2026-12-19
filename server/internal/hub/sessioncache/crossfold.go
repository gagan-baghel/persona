package sessioncache

// CrossFoldBook tracks which child machines carry rows folding across machine boundaries under a parent machine.
// It is the pure map/reconciliation core of the hub's listCache.crossFolded: parentMachine -> set of childMachine.
// The hub keeps the lock and triggers re-index passes; this book only owns the sets and the re-entrancy guard. The
// record stays unexported (CrossFoldBook is its alias) so the library adds no exported-field record.
type crossFoldBook struct {
	parents map[string]map[string]bool
	// Reindexing marks a re-index pass already running, so a nested cross-dependent refresh does not recurse.
	Reindexing bool
}

// CrossFoldBook is the exported alias the hub's runtimeList field names.
type CrossFoldBook = crossFoldBook

// NewCrossFoldBook creates an empty book.
func NewCrossFoldBook() *CrossFoldBook { return &crossFoldBook{} }

// Update reconciles childMid's references to parentMachines: parents no longer referenced by this child drop it, and
// the newly referenced parents gain it.
func (b *CrossFoldBook) Update(childMid string, parentMachines map[string]bool) {
	for pm, children := range b.parents {
		if !parentMachines[pm] {
			delete(children, childMid)
			if len(children) == 0 {
				delete(b.parents, pm)
			}
		}
	}
	if len(parentMachines) == 0 {
		return
	}
	if b.parents == nil {
		b.parents = map[string]map[string]bool{}
	}
	for pm := range parentMachines {
		if b.parents[pm] == nil {
			b.parents[pm] = map[string]bool{}
		}
		b.parents[pm][childMid] = true
	}
}

// Dependents returns the child machines that fold under parentMid, excluding the parent itself and any machine
// the hub has no indexed pass for (indexed reports whether the machine is present). The returned slice is stable
// enough for the caller's re-index loop; callers hold the sessions lock.
func (b *CrossFoldBook) Dependents(parentMid string, indexed func(mid string) bool) []string {
	dependents := b.parents[parentMid]
	if len(dependents) == 0 {
		return nil
	}
	var mids []string
	for childMid := range dependents {
		if childMid != parentMid && (indexed == nil || indexed(childMid)) {
			mids = append(mids, childMid)
		}
	}
	return mids
}

// RemoveMachine drops every reference involving mid (as a child or a parent) when a machine disappears.
func (b *CrossFoldBook) RemoveMachine(mid string) {
	for pm, children := range b.parents {
		delete(children, mid)
		if pm == mid || len(children) == 0 {
			delete(b.parents, pm)
		}
	}
}

// Parents returns the parent machines currently tracked (for tests/inspection).
func (b *CrossFoldBook) Parents() map[string]map[string]bool { return b.parents }
