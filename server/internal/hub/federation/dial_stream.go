package federation

import (
	"context"
	"net"
	"strconv"

	"github.com/nwverse/persona/server/internal/buswire"
)

// DialStream opens a multiplexed HTTP stream to the other hub. It was moved
// verbatim from the root peer_http.go so the link type owns its stream setup.
func (l *Link) DialStream(ctx context.Context) (net.Conn, error) {
	side := "a"
	if l.Dialer == l.H.HubID() {
		side = "d"
	}
	id := side + strconv.FormatInt(l.StreamN.Add(1), 10) + "_" + randomHex(4)
	if err := l.Mux.Open(id); err != nil {
		return nil, err
	}
	if _, err := buswire.Call(ctx, l.RPC, peerStreamMethod, peerStreamOpen{ID: id}); err != nil {
		l.Mux.Abort(id, err)
		return nil, err
	}
	mine, theirs := net.Pipe()
	l.Mux.Start(id, theirs)
	return mine, nil
}
