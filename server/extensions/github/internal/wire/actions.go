package wire

// WriteResult links the sent ledger entry and the cached thread to the same post.
type WriteResult struct {
	Repo             string
	Number           int
	Text, MessageRef string
}
