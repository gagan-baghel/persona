package capability

// Interaction is what a card asks to do, as capability tells it apart: inspect (read a file, search, or run a command a
// read-only check found safe), read the network, report to the party that started the session, write (change a file,
// or run a command no read-only check found safe), leave plan mode, or something else (a question, a tool that acts,
// any tool capability does not know). It is comparable. The zero Interaction is no interaction; only its constructors
// make one, and Decide raises a defect on it.
type Interaction struct{ interaction uint8 }

// InteractionInspect reads a file, searches, or runs a command a read-only check found safe.
func InteractionInspect() Interaction { return Interaction{interaction: 1} }

// InteractionNetRead reads the network: fetches a page or searches the web.
func InteractionNetRead() Interaction { return Interaction{interaction: 2} }

// InteractionReport reports to the party that started the session, or reads what it was sent.
func InteractionReport() Interaction { return Interaction{interaction: 3} }

// InteractionWrite changes a file, or runs a command no read-only check found safe.
func InteractionWrite() Interaction { return Interaction{interaction: 4} }

// InteractionLeavePlan asks to leave plan mode and carry a plan out.
func InteractionLeavePlan() Interaction { return Interaction{interaction: 5} }

// InteractionOther is anything else: a question, a tool that acts, a tool capability does not know.
func InteractionOther() Interaction { return Interaction{interaction: 6} }

// InteractionWorkspaceWrite is a native file operation verified at the execution site.
func InteractionWorkspaceWrite() Interaction { return Interaction{interaction: 7} }
