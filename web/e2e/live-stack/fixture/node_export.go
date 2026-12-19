package node

import "context"

// FixtureCheckpoint is one captured checkpoint, for the browser fixture only (not built into Persona).
type FixtureCheckpoint struct {
	Turn int64
	Ref  string
	Hash string
}

// FixtureCapture calls the real checkpoint capture used when a turn ends.
func FixtureCapture(ctx context.Context, n *Node, cwd, session string, turn int64) (FixtureCheckpoint, error) {
	res, err := n.captureCheckpoint(ctx, cwd, session, turn)
	return FixtureCheckpoint{Turn: res.Turn, Ref: res.Ref, Hash: res.Hash}, err
}
