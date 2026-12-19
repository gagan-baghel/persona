package assistant

import (
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/fleetstate"
)

// asksMemo keeps what each session's last words ask, by machine and session, while those words stay the same.
type asksMemo struct {
	mu    sync.Mutex
	m     *fleetstate.Asks    // made on the first list; a test puts nil here to decorate a list afresh
	askOf func(string) string // closeout.AskOf when nil (tests count the reads)
}

// askReader reads what sessions ask for one decorated list of a machine (fleetstate.AsksReader). Its zero value reads
// every text afresh.
type askReader struct{ r fleetstate.AsksReader }

func (m *asksMemo) reader(machine string, complete bool) askReader {
	m.mu.Lock()
	if m.m == nil {
		m.m = new(fleetstate.Asks)
	}
	asks, askOf := m.m, m.askOf
	m.mu.Unlock()
	return askReader{asks.Reader(machine, complete, askOf)}
}

func (r askReader) of(sid, text string) string { return r.r.Of(sid, text) }

func (r askReader) done() { r.r.Done() }
