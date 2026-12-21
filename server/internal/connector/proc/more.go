package proc

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Settings, settlement, machine events and sign-in sources go to the
// program only when its manifest declares the capability (connector.As).

// Options are the settings as the program last gave them (or as the hub last set them, before it ran).
func (c *Conn) Options() json.RawMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.options
}

// SetOptions gives the program the user's settings; one not running gets them when it starts (syncOptions). A run
// ending under the call counts as not running: the settings stay pending for the next one instead of being lost.
func (c *Conn) SetOptions(raw json.RawMessage) error {
	c.optionsEdit.Lock()
	defer c.optionsEdit.Unlock()
	ctx := c.life()
	gen := c.optionsGeneration()
	accepted, linkGen, sent, err := c.sendOptions(ctx, raw)
	if err == nil {
		c.keepOptions(accepted, sent && ctx.Err() == nil, gen, linkGen)
	}
	return err
}

// StageOptions asks the program to accept the value using the existing
// options.set protocol. The manager publishes its cached value after commit,
// or restores the program's previous options if the transaction fails. On
// success the caller must invoke exactly one of those two functions.
func (c *Conn) StageOptions(raw json.RawMessage) (json.RawMessage, func(), func() error, error) {
	c.optionsEdit.Lock()
	ctx := c.life()
	gen := c.optionsGeneration()
	before := c.Options()
	var accepted json.RawMessage
	var linkGen uint64
	var sent bool
	skipSend := false
	if before == nil {
		var old serve.OptionsResult
		err := c.call(ctx, serve.MOptionsGet, struct{}{}, &old)
		if errors.Is(err, errNotRunning) || (err != nil && ctx.Err() != nil) {
			accepted = raw
			skipSend = true
		} else if err != nil {
			c.optionsEdit.Unlock()
			return nil, nil, nil, err
		} else {
			before = old.Options
		}
	}
	if !skipSend {
		var err error
		accepted, linkGen, sent, err = c.sendOptions(ctx, raw)
		if err != nil {
			c.optionsEdit.Unlock()
			return nil, nil, nil, err
		}
	}
	publish := func() {
		c.keepOptions(accepted, sent && ctx.Err() == nil, gen, linkGen)
		c.optionsEdit.Unlock()
	}
	discard := func() error {
		defer c.optionsEdit.Unlock()
		if !sent {
			return nil
		}
		restoreCtx := c.life()
		restoreGen := c.optionsGeneration()
		if len(before) == 0 {
			c.keepOptions(nil, false, restoreGen, 0)
			return nil
		}
		_, restoredLinkGen, restored, err := c.sendOptions(restoreCtx, before)
		// A failed restore leaves the old options pending for startup replay
		// or the next refresh of this program.
		c.keepOptions(before, restored && err == nil && restoreCtx.Err() == nil, restoreGen, restoredLinkGen)
		return err
	}
	return accepted, publish, discard, nil
}

func (c *Conn) sendOptions(ctx context.Context, raw json.RawMessage) (json.RawMessage, uint64, bool, error) {
	var linkGen uint64
	if l := c.cfg.Link; l != nil {
		linkGen = l.Proc.Generation()
	}
	err := c.call(ctx, serve.MOptionsSet, serve.OptionsParams{Options: raw}, nil)
	if errors.Is(err, errNotRunning) || (err != nil && ctx.Err() != nil) {
		return raw, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	if l := c.cfg.Link; l != nil && linkGen == 0 {
		linkGen = l.Proc.Generation()
	}
	// The program took raw: keep it until the same generation says what it kept, so a failed read or a concurrent
	// restart neither stores nor re-sends the settings from another run.
	if c.cfg.Link == nil || (linkGen != 0 && c.cfg.Link.Proc.Generation() == linkGen) {
		if kept := c.readOptions(func(method string, params, out any) error {
			return c.call(ctx, method, params, out)
		}); kept != nil && (c.cfg.Link == nil || c.cfg.Link.Proc.Generation() == linkGen) {
			raw = kept
		}
	}
	return raw, linkGen, true, nil
}

func (c *Conn) optionsGeneration() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

func (c *Conn) keepOptions(raw json.RawMessage, sent bool, generation, linkGen uint64) {
	c.mu.Lock()
	same := sent && generation == c.gen
	if same && c.cfg.Link != nil {
		same = linkGen != 0 && c.cfg.Link.Proc.Generation() == linkGen
	}
	c.options, c.sent = raw, same
	if same {
		c.sentLinkGen = linkGen
	} else {
		c.sentLinkGen = 0
	}
	c.mu.Unlock()
}

// syncOptions, right after the program (re)started, gives it the user's choice of sign-in (SetAuth) and the settings
// the hub set, then reads the settings it keeps. When the program does not take either, nothing is marked sent and
// the hub's settings stay pending, so the next refresh tries again instead of keeping the program's defaults.
func (c *Conn) syncOptions(ctx context.Context, call func(method string, params, out any) error) {
	c.optionsEdit.Lock()
	defer c.optionsEdit.Unlock()
	var linkGen uint64
	if l := c.cfg.Link; l != nil {
		linkGen = l.Proc.Generation()
	}
	c.mu.Lock()
	pending, sent, sentLinkGen, auth, gen, peer := c.options, c.sent, c.sentLinkGen, c.auth, c.gen, c.peer
	c.mu.Unlock()
	if c.cfg.Link != nil && linkGen != 0 {
		sent = sent && sentLinkGen == linkGen
	}
	if sent {
		return
	}
	sameRunLocked := func() bool {
		if c.gen != gen || ctx.Err() != nil {
			return false
		}
		if l := c.cfg.Link; l != nil {
			return linkGen == 0 || l.Proc.Generation() == linkGen
		}
		return c.peer == peer
	}
	if auth != nil {
		if err := call(serve.MAuthSet, auth, nil); err != nil {
			c.cfg.Logf("connector %s: sign-in source: %v", c.cfg.ID, err)
			return
		}
	}
	if !c.Manifest().Has(connector.CapOptions) {
		c.mu.Lock()
		if sameRunLocked() {
			c.sent, c.sentLinkGen = true, linkGen
		}
		c.mu.Unlock()
		return
	}
	if len(pending) > 0 {
		if err := call(serve.MOptionsSet, serve.OptionsParams{Options: pending}, nil); err != nil {
			c.cfg.Logf("connector %s: settings: %v", c.cfg.ID, err)
			return
		}
	}
	if saved := c.readOptions(call); saved != nil {
		pending = saved
	}
	c.mu.Lock()
	if sameRunLocked() {
		c.options, c.sent, c.sentLinkGen = pending, true, linkGen
	}
	c.mu.Unlock()
}

func (c *Conn) readOptions(call func(method string, params, out any) error) json.RawMessage {
	var out serve.OptionsResult
	if err := call(serve.MOptionsGet, struct{}{}, &out); err != nil {
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != serve.CodeNoCapability {
			c.cfg.Logf("connector %s: read settings: %v", c.cfg.ID, err)
		}
		return nil
	}
	return out.Options
}

// Settle asks the program which of the open items' threads are over; none when it cannot answer.
func (c *Conn) Settle(ctx context.Context, threads []string) map[string]string {
	var out serve.SettleResult
	if err := c.call(ctx, serve.MSettle, serve.SettleParams{Threads: threads}, &out); err != nil {
		c.cfg.Logf("connector %s: settle: %v", c.cfg.ID, err)
		return map[string]string{}
	}
	if out.Settled == nil {
		return map[string]string{}
	}
	return out.Settled
}

// MachineOnline tells the program a computer connected (in the background: the hub does not wait). The call ends
// with the connector's run; a refusal is logged, as the program then never hears the computer is back.
func (c *Conn) MachineOnline(id string) {
	ctx := c.life()
	go func() {
		err := c.call(ctx, serve.MMachineOnline, serve.MachineParams{Machine: id}, nil)
		if err == nil || errors.Is(err, errNotRunning) || ctx.Err() != nil {
			return
		}
		if re := (*rpc.Error)(nil); errors.As(err, &re) && re.Code == serve.CodeNoCapability {
			return
		}
		c.cfg.Logf("connector %s: %s %s: %v", c.cfg.ID, serve.MMachineOnline, id, err)
	}()
}

// Auth is where the program's sign-in comes from (auth.get).
func (c *Conn) Auth(ctx context.Context) (serve.AuthView, error) {
	var v serve.AuthView
	err := c.call(ctx, serve.MAuthGet, struct{}{}, &v)
	return v, err
}

// SetAuth gives the program the user's choice of where its sign-in comes from (auth.set), and again at each start;
// one not running gets it when it starts (the view is then the choice alone).
func (c *Conn) SetAuth(ctx context.Context, a serve.AuthSource) (serve.AuthView, error) {
	c.optionsEdit.Lock()
	defer c.optionsEdit.Unlock()
	gen := c.optionsGeneration()
	var linkGen uint64
	if l := c.cfg.Link; l != nil {
		linkGen = l.Proc.Generation()
	}
	var v serve.AuthView
	err := c.call(ctx, serve.MAuthSet, a, &v)
	if errors.Is(err, errNotRunning) {
		c.mu.Lock()
		c.auth = &a
		c.sent, c.sentLinkGen = false, 0
		c.mu.Unlock()
		return serve.AuthView{Source: a.Source, Machine: a.Machine}, nil
	}
	if err != nil {
		return v, err
	}
	c.mu.Lock()
	c.auth = &a
	same := gen == c.gen
	if same && c.cfg.Link != nil {
		same = linkGen != 0 && c.cfg.Link.Proc.Generation() == linkGen
	}
	if !same {
		c.sent, c.sentLinkGen = false, 0
	}
	c.mu.Unlock()
	return v, nil
}

// ghToken answers credentials.gh_token through Config.GhToken; the token goes to the program only, never a log.
func (c *Conn) ghToken(ctx context.Context, params json.RawMessage) (any, error) {
	if c.cfg.GhToken == nil {
		return nil, &rpc.Error{Code: serve.CodeNotPermitted, Message: "this extension was not granted gh_login"}
	}
	var p serve.GhTokenParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	tok, err := c.cfg.GhToken(ctx, p.Machine, p.Host)
	if err != nil {
		var re *rpc.Error
		if errors.As(err, &re) {
			return nil, re
		}
		return nil, &rpc.Error{Message: err.Error()}
	}
	return serve.GhTokenResult{Token: tok}, nil
}
