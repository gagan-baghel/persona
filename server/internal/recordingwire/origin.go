package recordingwire

// ConversationOrigin is one conversation's origin as the core keeps it: the origin name, the ref it came from, the
// machine and session that host it, and the extension that produced it. The recording Host's ConversationOrigins and
// OriginsOf return it; the module and the core alias this one type instead of each declaring the same shape.
type ConversationOrigin struct {
	Origin  string
	Ref     string
	Machine string
	Session string
	Ext     string
}
