package feishubot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/botcard"
)

// The long connection (Open Platform "Receive events through a persistent connection"): the app asks for a WebSocket address with its id and secret, and
// events and card callbacks arrive on it as protobuf frames. The hub needs no public address; Feishu keeps the
// connection's events for the app, so one lost while reconnecting is delivered again (by event id: handlers dedupe).
//
// Protocol (as the official SDKs speak it):
//   - POST <domain>/callback/ws/endpoint {"AppID","AppSecret"} → {code, msg, data: {URL, ClientConfig}}; the URL's
//     query names the connection (device_id) and the service id pings carry.
//   - The client pings every ClientConfig.PingInterval seconds (a control frame, header type=ping); the pong may carry
//     a new ClientConfig.
//   - A data frame's headers say its type (event / card), message id and, for a message split in parts, sum and seq.
//     The client answers each with the same frame, the payload replaced by {"code":200,"data":<base64 JSON>}; a card
//     callback's data is the toast / card to show at once. Feishu waits about 3 s for it and then retries.

// eventTurnWait is how long an event waits for the one before it: the handler returns quickly, so only a stuck one
// is waited for that long.
const eventTurnWait = 3 * time.Second

type clientConfig struct {
	ReconnectCount    int `json:"ReconnectCount,omitempty"`
	ReconnectInterval int `json:"ReconnectInterval,omitempty"`
	ReconnectNonce    int `json:"ReconnectNonce,omitempty"`
	PingInterval      int `json:"PingInterval,omitempty"`
}

const (
	defaultPing          = 2 * time.Minute
	pongGrace            = 5 * time.Second
	minBackoff           = 2 * time.Second
	maxBackoff           = time.Minute
	partsLifetime        = 10 * time.Second
	maxPartialAge        = 2 * time.Minute
	maxParts             = 1024
	maxCombinedBytes     = 16 << 20
	maxPartialTotalBytes = 32 << 20
	maxPartialMessages   = 64
)

// Conn is one app's long connection.
type Conn struct {
	api     *Client
	handler Handler
	logf    func(string, ...any)

	mu           sync.Mutex
	state        ConnState
	ping         time.Duration
	parts        map[string]*partial
	partialBytes int              // retained message IDs and payload bytes
	now          func() time.Time // the current moment (time.Now; overridable in tests)
}

type partial struct {
	bufs      [][]byte
	bytes     int // payload bytes; the global count also includes the message ID
	at        time.Time
	createdAt time.Time
}

func NewConn(api *Client, handler Handler, logf func(string, ...any)) *Conn {
	return &Conn{api: api, handler: handler, logf: logf, ping: defaultPing, parts: map[string]*partial{}, now: time.Now}
}

// State is the connection's state now.
func (c *Conn) State() ConnState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Run keeps the connection up until ctx ends, reconnecting with backoff; the same failure is logged once.
func (c *Conn) Run(ctx context.Context) {
	backoff := minBackoff
	lastErr := ""
	for ctx.Err() == nil {
		start := time.Now()
		err := c.once(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			backoff = minBackoff
		}
		c.mu.Lock()
		c.state.Connected, c.state.Since, c.state.Error = false, time.Now(), err.Error()
		c.mu.Unlock()
		if msg := err.Error(); msg != lastErr {
			c.logf("feishu bot: %v; reconnecting (backoff up to %s)", err, maxBackoff)
			lastErr = msg
		}
		// Feishu asks for some jitter so that a fleet of clients does not come back at once.
		wait := backoff + time.Duration(rand.Int64N(int64(time.Second)))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// endpoint asks for the connection's address.
func (c *Conn) endpoint(ctx context.Context) (string, *clientConfig, bool, error) {
	if c.api.tokens != nil {
		return c.tokenSourceEndpoint(ctx)
	}
	body, _ := json.Marshal(map[string]string{"AppID": c.api.appID, "AppSecret": c.api.appSecret})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.api.domain+"/callback/ws/endpoint", bytes.NewReader(body))
	if err != nil {
		return "", nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("locale", "zh")
	resp, err := c.api.http.Do(req)
	if err != nil {
		return "", nil, false, err
	}
	defer resp.Body.Close()
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data *struct {
			URL          string        `json:"URL"`
			ClientConfig *clientConfig `json:"ClientConfig"`
		} `json:"data"`
	}
	if err := decodeBoundedJSON(resp.Body, controlResponseLimit, &out); err != nil {
		return "", nil, false, fmt.Errorf("endpoint: HTTP %d: %w", resp.StatusCode, err)
	}
	if out.Code != 0 || out.Data == nil || out.Data.URL == "" {
		return "", nil, false, &APIError{Code: out.Code, Msg: out.Msg, Op: "endpoint"}
	}
	// A redirect can change the endpoint that supplied the address. Require the final response from the
	// original official endpoint, with a verified TLS peer.
	official := (c.api.domain == DomainFeishu || c.api.domain == DomainLark) &&
		resp.Request.URL.String() == req.URL.String() && verifiedTLS(resp)
	return out.Data.URL, out.Data.ClientConfig, official, nil
}

// tokenSourceEndpoint is the address the app's token source gives (NewWithTokens). It counts as the official endpoint's
// only on the two clouds and only for a host of the app's own cloud (feishu.cn or larksuite.com, or a name under it):
// the dial itself still has to be wss with a verified TLS peer on that host before callbacks are marked official. A
// private deployment's, or another host's, never is.
func (c *Conn) tokenSourceEndpoint(ctx context.Context) (string, *clientConfig, bool, error) {
	raw, ping, err := c.api.tokens.Endpoint(ctx)
	if err != nil {
		return "", nil, false, err
	}
	if raw == "" {
		return "", nil, false, &APIError{Op: "endpoint", Msg: "the token source answered no address"}
	}
	var cfg *clientConfig
	if ping > 0 {
		cfg = &clientConfig{PingInterval: int(ping / time.Second)}
	}
	return raw, cfg, cloudHost(c.api.domain, raw), nil
}

// cloudHost says whether raw's host is the cloud of domain's: feishu.cn for Feishu's open platform, larksuite.com for
// Lark's, or a name under it. Any other domain (a private deployment) has none.
func cloudHost(domain, raw string) bool {
	cloud := platformCloud(domain)
	if cloud == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == cloud || strings.HasSuffix(host, "."+cloud)
}

// platformCloud is the cloud's own domain of one of the two open platforms, read from its constant (DomainFeishu,
// DomainLark): the platform's host without its "open." label. "" for any other domain.
func platformCloud(domain string) string {
	if domain != DomainFeishu && domain != DomainLark {
		return ""
	}
	u, err := url.Parse(domain)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "open.")
}

func verifiedTLS(resp *http.Response) bool {
	return resp.TLS != nil && len(resp.TLS.VerifiedChains) != 0
}

func (c *Conn) configure(cfg *clientConfig) {
	if cfg == nil || cfg.PingInterval <= 0 {
		return
	}
	c.mu.Lock()
	c.ping = time.Duration(cfg.PingInterval) * time.Second
	c.mu.Unlock()
}

func (c *Conn) pingEvery() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ping
}

// once runs one connection until it fails.
func (c *Conn) once(ctx context.Context) error {
	ectx, cancel := context.WithTimeout(ctx, 15*time.Second)
	raw, cfg, official, err := c.endpoint(ectx)
	cancel()
	if err != nil {
		return err
	}
	c.configure(cfg)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "wss" && u.Scheme != "ws") {
		return fmt.Errorf("endpoint: bad address")
	}
	service, _ := strconv.ParseInt(u.Query().Get("service_id"), 10, 32)

	dctx, dcancel := context.WithTimeout(ctx, 15*time.Second)
	ws, resp, err := websocket.Dial(dctx, raw, &websocket.DialOptions{HTTPClient: c.api.http})
	dcancel()
	if err != nil {
		if resp != nil && resp.Header.Get("Handshake-Status") != "" {
			return fmt.Errorf("handshake: %s %s", resp.Header.Get("Handshake-Status"), resp.Header.Get("Handshake-Msg"))
		}
		return fmt.Errorf("dial: %w", err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(16 << 20)
	c.mu.Lock()
	clear(c.parts) // a partial from a previous connection cannot inherit this connection's proof
	c.partialBytes = 0
	c.state.Connected, c.state.Since, c.state.Error = true, time.Now(), ""
	c.mu.Unlock()
	c.logf("feishu bot: connected")

	cctx, stop := context.WithCancel(ctx)
	defer stop()
	if official && u.Scheme == "wss" && verifiedTLS(resp) && resp.Request.URL.Host == u.Host {
		cctx = botcard.WithOfficialConnection(cctx)
	}
	var wmu sync.Mutex
	write := func(f *Frame) error {
		wmu.Lock()
		defer wmu.Unlock()
		wctx, cancel := context.WithTimeout(cctx, 10*time.Second)
		defer cancel()
		return ws.Write(wctx, websocket.MessageBinary, f.Marshal())
	}
	go func() {
		for {
			ping := &Frame{Service: int32(service), Method: frameControl, Headers: []Header{{Key: "type", Value: "ping"}}}
			if err := write(ping); err != nil {
				stop()
				return
			}
			// A split message whose rest never arrives leaves a partial (up to the read limit in
			// size); piggyback the sweep on the ping so it is reaped even with no more data frames.
			c.sweepParts()
			select {
			case <-cctx.Done():
				return
			case <-time.After(c.pingEvery()):
			}
		}
	}()
	var lastEvent chan struct{} // closed once the last event frame read is handled
	for {
		// A peer gone without closing (sleep, NAT, network change) would leave Read waiting forever: Feishu answers
		// every ping, so silence longer than two of them means the connection is dead.
		rctx, cancel := context.WithTimeout(cctx, 2*c.pingEvery()+pongGrace)
		typ, data, err := ws.Read(rctx)
		cancel()
		if err != nil {
			if cctx.Err() != nil && ctx.Err() == nil {
				return errors.New("ping failed")
			}
			return fmt.Errorf("read: %w", err)
		}
		if typ != websocket.MessageBinary {
			continue
		}
		f, err := UnmarshalFrame(data)
		if err != nil {
			continue
		}
		switch f.Method {
		case frameControl:
			if f.Header("type") == "pong" && len(f.Payload) > 0 {
				var cfg clientConfig
				if json.Unmarshal(f.Payload, &cfg) == nil {
					c.configure(&cfg)
				}
			}
		case frameData:
			if f.Header("type") != "event" {
				go c.data(cctx, f, write) // a card press: answered at once, not behind the events
				continue
			}
			// Events are handled in the order they came: each in its own goroutine, one sent right after another
			// could reach the handler first (two messages to the bot taken the wrong way round). One stuck in the
			// handler holds the next for eventTurnWait at most.
			prev, done := lastEvent, make(chan struct{})
			lastEvent = done
			go func() {
				defer close(done)
				if prev != nil {
					t := time.NewTimer(eventTurnWait)
					select {
					case <-prev:
					case <-t.C:
					}
					t.Stop()
				}
				c.data(cctx, f, write)
			}()
		}
	}
}

// data handles one data frame (or a part of one) and answers it.
func (c *Conn) data(ctx context.Context, f *Frame, write func(*Frame) error) {
	typ := f.Header("type")
	if typ != "event" && typ != "card" {
		return
	}
	payload := f.Payload
	if f.Header("sum") != "" {
		sum, ok := f.HeaderInt("sum")
		if !ok || sum < 1 {
			return
		}
		if sum > 1 {
			seq, ok := f.HeaderInt("seq")
			if !ok {
				return
			}
			if payload = c.combine(ctx, f.Header("message_id"), sum, seq, payload); payload == nil {
				return
			}
		}
	}
	c.mu.Lock()
	c.state.LastEvent = time.Now()
	c.mu.Unlock()
	start := time.Now()
	var res any
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("handler panicked: %v", r)
			}
		}()
		res, err = c.handler(ctx, payload)
	}()
	code := http.StatusOK
	var body []byte
	if err != nil {
		c.logf("feishu bot: event: %v", err)
		code = http.StatusInternalServerError
	} else if res != nil {
		body, _ = json.Marshal(res)
	}
	resp, _ := json.Marshal(struct {
		Code    int               `json:"code"`
		Headers map[string]string `json:"headers"`
		Data    []byte            `json:"data"`
	}{code, nil, body})
	out := *f
	out.Headers = append(append([]Header{}, f.Headers...), Header{Key: "biz_rt", Value: strconv.FormatInt(time.Since(start).Milliseconds(), 10)})
	out.Payload = resp
	if err := write(&out); err != nil {
		c.logf("feishu bot: answer an event: %v", err)
	}
}

// combine collects the parts of a split message; it returns the whole payload once every part is in.
// The idle clock restarts with every accepted part, so a slow link can cross partsLifetime. A hard
// absolute age and per-message / aggregate budgets keep retransmissions from retaining state forever.
func (c *Conn) combine(ctx context.Context, id string, sum, seq int, b []byte) []byte {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil || id == "" || sum < 2 || sum > maxParts || seq < 0 || seq >= sum {
		return nil
	}
	if p := c.parts[id]; p != nil && now.Sub(p.createdAt) > maxPartialAge {
		c.dropPartial(id)
		return nil
	}
	for k, q := range c.parts {
		if k != id && (now.Sub(q.at) > partsLifetime || now.Sub(q.createdAt) > maxPartialAge) {
			c.dropPartial(k)
		}
	}
	if b == nil {
		b = []byte{}
	}
	p := c.parts[id]
	messageBytes := len(b)
	if p != nil && len(p.bufs) == sum {
		messageBytes = p.bytes - len(p.bufs[seq]) + len(b)
	}
	totalBytes := c.partialBytes + messageBytes
	if p == nil {
		totalBytes += len(id)
	} else {
		totalBytes -= p.bytes
	}
	if messageBytes > maxCombinedBytes {
		c.dropPartial(id)
		return nil
	}
	if totalBytes > maxPartialTotalBytes || p == nil && len(c.parts) >= maxPartialMessages {
		return nil
	}
	if p == nil {
		p = &partial{bufs: make([][]byte, sum), createdAt: now}
		c.parts[id] = p
	} else if len(p.bufs) != sum {
		p.bufs = make([][]byte, sum)
	}
	p.at, p.bytes, p.bufs[seq] = now, messageBytes, b
	c.partialBytes = totalBytes
	for _, part := range p.bufs {
		if part == nil {
			return nil
		}
	}
	all := make([]byte, 0, p.bytes)
	for _, part := range p.bufs {
		all = append(all, part...)
	}
	c.dropPartial(id)
	return all
}

// dropPartial removes one entry and releases its exact share of the aggregate budget; c.mu is held.
func (c *Conn) dropPartial(id string) {
	if p := c.parts[id]; p != nil {
		c.partialBytes -= p.bytes + len(id)
		delete(c.parts, id)
	}
}

// sweepParts drops partials whose last part arrived more than partsLifetime ago or whose absolute
// age passed maxPartialAge. The ping tick calls it so abandoned partials are reaped with no data frames.
func (c *Conn) sweepParts() {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, p := range c.parts {
		if now.Sub(p.at) > partsLifetime || now.Sub(p.createdAt) > maxPartialAge {
			c.dropPartial(k)
		}
	}
}
