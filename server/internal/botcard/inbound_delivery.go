package botcard

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Inbound delivery sentinels shared across the assistant core, lark module, and extmgr.
var (
	// ErrDeviceInventoryUnavailable reports a transient failure reading the machine inventory
	// (such as a hub bus disconnect or RPC timeout), distinct from a missing machine configuration.
	ErrDeviceInventoryUnavailable = errors.New("device inventory unavailable")
	// ErrNoAssistantMachine reports that no configured assistant machine exists in a confirmed inventory.
	ErrNoAssistantMachine = errors.New("no assistant machine")
)

// DefaultInboundBusWait bounds how long an inbound chat worker queues while the hub bus reconnects.
const DefaultInboundBusWait = 55 * time.Second

// DefaultInboundRetryDelays is the bounded short backoff for transient target/delivery failures (13s total <= 15s).
var DefaultInboundRetryDelays = []time.Duration{
	1 * time.Second,
	2 * time.Second,
	4 * time.Second,
	6 * time.Second,
}

type localizedErr struct {
	msg   string
	cause error
}

func (e *localizedErr) Error() string { return e.msg }
func (e *localizedErr) Unwrap() error { return e.cause }

// WrapLocalizedError returns an error whose Error() is msg and whose Unwrap() is cause.
func WrapLocalizedError(cause error, msg string) error {
	return &localizedErr{msg: msg, cause: cause}
}

type userSafeErr struct {
	code string
	msg  string
}

func (e *userSafeErr) Error() string { return e.msg }

// WrapUserError marks a plain, user-facing refusal message as safe to show directly in a chat without
// triggering an internal failure alert.
func WrapUserError(code, msg string) error {
	return &userSafeErr{code: code, msg: msg}
}

// IsInboundTransient reports whether err represents a transient connectivity or service-switch failure
// that should be retried with bounded backoff instead of being treated as a missing configuration.
func IsInboundTransient(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, ErrDeviceInventoryUnavailable) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if errors.Is(err, ErrNoAssistantMachine) {
		return false
	}
	var safe *userSafeErr
	if errors.As(err, &safe) {
		return false
	}
	low := strings.ToLower(err.Error())
	for _, needle := range []string{
		"not connected to the hub",
		"hub stopping",
		"connection refused",
		"connection reset",
		"service unavailable",
		"http 503",
		"503 service",
		"context deadline exceeded",
		"device inventory unavailable",
		"try_again",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

// IsInboundNotDelivered reports errors that prove an outbound call never reached its target,
// so retrying is safe even for non-idempotent operations such as starting a new conversation.
// Ambiguous in-flight failures (context.DeadlineExceeded, connection reset, 503) return false.
func IsInboundNotDelivered(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, ErrDeviceInventoryUnavailable) || errors.Is(err, rpc.ErrNotSent) || errors.Is(err, rpc.ErrNotWritten) {
		return true
	}
	var re *rpc.Error
	if errors.As(err, &re) && (re.Code == "stale_connection" || re.Code == assistantwire.CodeTryAgain) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "not connected to the hub") || strings.Contains(low, "hub stopping")
}

// ClassifyInboundFailure maps an inbound chat delivery failure to safe user-facing copy, an internal
// diagnostic error code, and whether the owner/main chat should receive a structured alert.
// Raw internal err.Error() text is never interpolated into the chat message.
func ClassifyInboundFailure(lang i18n.Lang, err error, recorded bool) (chatText, code string, alert bool) {
	var safe *userSafeErr
	if errors.As(err, &safe) {
		if recorded {
			return i18n.T(lang, "assistant-feishu.thread_recorded_not_sent", i18n.Args{"error": safe.msg}), safe.code, false
		}
		return safe.msg, safe.code, false
	}
	var reason string
	switch {
	case IsInboundTransient(err):
		code = inboundTransientCode(err)
		reason = i18n.T(lang, "assistant-feishu.send_transient")
		alert = true
	case errors.Is(err, ErrNoAssistantMachine):
		code = "no_machine"
		reason = i18n.T(lang, "assistant-feishu.send_unavailable")
		alert = true
	default:
		code = inboundOtherCode(err)
		reason = i18n.T(lang, "assistant-feishu.send_unavailable")
		alert = true
	}
	if recorded {
		return i18n.T(lang, "assistant-feishu.thread_recorded_not_sent", i18n.Args{"error": reason}), code, alert
	}
	return reason, code, alert
}

// FormatExternalNotSent produces safe user-facing copy for extmgr handoff failures without leaking raw err.Error().
func FormatExternalNotSent(lang i18n.Lang, err error) string {
	text, _, _ := ClassifyInboundFailure(lang, err, false)
	return text
}

func inboundTransientCode(err error) string {
	if err == nil {
		return "transient_unavailable"
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "not connected to the hub"), strings.Contains(low, "hub stopping"):
		return "bus_disconnected"
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(low, "deadline exceeded"), strings.Contains(low, "timeout"):
		return "inventory_timeout"
	case strings.Contains(low, "503"), strings.Contains(low, "service unavailable"):
		return "service_unavailable"
	default:
		return "transient_unavailable"
	}
}

func inboundOtherCode(err error) string {
	if err == nil {
		return "delivery_failed"
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "offline"), strings.Contains(low, "node down"), strings.Contains(low, "disconnected"):
		return "machine_offline"
	case strings.Contains(low, "todo"):
		return "todos_unavailable"
	default:
		return "delivery_failed"
	}
}

// SleepContext sleeps for d or returns ctx.Err() if ctx ends first.
func SleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RetryTransient runs fn and retries transient failures using delays while respecting ctx cancellation.
func RetryTransient(
	ctx context.Context,
	delays []time.Duration,
	sleep func(context.Context, time.Duration) error,
	isRetryable func(error) bool,
	onRetry func(attempt int, delay time.Duration, err error),
	fn func() error,
) error {
	if sleep == nil {
		sleep = SleepContext
	}
	if isRetryable == nil {
		isRetryable = IsInboundTransient
	}
	var err error
	for attempt := 0; ; attempt++ {
		err = fn()
		if err == nil || ctx.Err() != nil || !isRetryable(err) || attempt >= len(delays) {
			return err
		}
		delay := delays[attempt]
		if onRetry != nil {
			onRetry(attempt+1, delay, err)
		}
		if serr := sleep(ctx, delay); serr != nil {
			return err
		}
	}
}

// InboundBusGate orders inbound chat workers FIFO when the hub bus is reconnecting so messages
// arriving during a hub switch or edge recreate wait for recovery in arrival order and resume cleanly.
type InboundBusGate struct {
	mu        sync.Mutex
	tail      chan struct{}
	deadlines map[string]time.Time
}

type inboundBusDeadlineKey struct{}

// WithInboundBusDeadline attaches a shared hub-bus wait deadline to ctx so gate wait,
// target resolution, and run start share a single bounded wait budget.
func WithInboundBusDeadline(ctx context.Context, deadline time.Time) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, inboundBusDeadlineKey{}, deadline)
}

func (g *InboundBusGate) setDeadline(messageID string, deadline time.Time) {
	if messageID == "" {
		return
	}
	g.mu.Lock()
	if g.deadlines == nil {
		g.deadlines = map[string]time.Time{}
	}
	g.deadlines[messageID] = deadline
	g.mu.Unlock()
}

func (g *InboundBusGate) takeDeadline(messageID string) (time.Time, bool) {
	if messageID == "" {
		return time.Time{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	d, ok := g.deadlines[messageID]
	if ok {
		delete(g.deadlines, messageID)
	}
	return d, ok
}

// InboundContext creates a bounded worker context carrying the shared hub-bus wait deadline
// recorded when messageID entered the gate (or now+busWait when called directly).
func InboundContext(gate *InboundBusGate, messageID string, turnTimeout, busWait time.Duration, now func() time.Time) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), turnTimeout)
	if now == nil {
		now = time.Now
	}
	if busWait <= 0 {
		busWait = DefaultInboundBusWait
	}
	deadline, ok := gate.takeDeadline(messageID)
	if !ok {
		deadline = now().Add(busWait)
	}
	return WithInboundBusDeadline(ctx, deadline), cancel
}

// Reserve takes the next FIFO position in the gate. The caller must pass prev to Await and always call release.
func (g *InboundBusGate) Reserve() (prev <-chan struct{}, release func()) {
	done := make(chan struct{})
	g.mu.Lock()
	prev, g.tail = g.tail, done
	g.mu.Unlock()
	var once sync.Once
	return prev, func() { once.Do(func() { close(done) }) }
}

// Await waits in arrival order when the hub bus is disconnected (or an earlier arrival is still waiting for recovery).
// When the bus is already connected and no earlier waiter holds the gate, it returns immediately with waited=false.
// onWait receives reason="bus" when the hub bus is currently disconnected, or reason="prev" when the bus is already
// connected and this arrival is draining behind an earlier disconnected waiter.
func (g *InboundBusGate) Await(
	ctx context.Context,
	prev <-chan struct{},
	connected func() bool,
	waitConnected func(context.Context) error,
	timeout time.Duration,
	now func() time.Time,
	onWait func(reason string, timeout time.Duration),
	onDone func(reason string, waited time.Duration, err error),
) (waited bool, err error) {
	if connected == nil || waitConnected == nil {
		return false, nil
	}
	prevPending := false
	if prev != nil {
		select {
		case <-prev:
		default:
			prevPending = true
		}
	}
	busUp := connected()
	if !prevPending && busUp {
		return false, nil
	}
	if now == nil {
		now = time.Now
	}
	if timeout <= 0 {
		timeout = DefaultInboundBusWait
	}
	reason := "bus"
	if busUp {
		reason = "prev"
	}
	start := now()
	if onWait != nil {
		onWait(reason, timeout)
	}
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if prevPending {
		select {
		case <-prev:
		case <-wctx.Done():
			err = wctx.Err()
			if onDone != nil {
				onDone(reason, now().Sub(start), err)
			}
			return true, err
		}
	}
	if !connected() {
		reason = "bus"
		err = waitConnected(wctx)
	}
	if onDone != nil {
		onDone(reason, now().Sub(start), err)
	}
	return true, err
}

// WaitReady waits in arrival order for the hub bus to recover and emits structured start/done logs.
// It returns true when it actually waited for bus recovery or an earlier disconnected waiter.
func (g *InboundBusGate) WaitReady(
	ctx context.Context,
	prev <-chan struct{},
	connected func() bool,
	waitConnected func(context.Context) error,
	timeout time.Duration,
	now func() time.Time,
	chatID, threadID, messageID string,
	logf func(string, ...any),
) (waited bool, err error) {
	return g.Await(ctx, prev, connected, waitConnected, timeout, now,
		func(reason string, limit time.Duration) {
			if logf == nil {
				return
			}
			if reason == "prev" {
				logf("bots: inbound bus recovery queue draining, message=%s chat=%s thread=%s waiting_on=prev wait_limit=%s", messageID, chatID, threadID, limit)
				return
			}
			logf("bots: inbound bus disconnected, queueing message=%s chat=%s thread=%s waiting_on=bus wait_limit=%s", messageID, chatID, threadID, limit)
		},
		func(reason string, waited time.Duration, err error) {
			if logf == nil {
				return
			}
			if err != nil {
				logf("bots: inbound bus wait ended without reconnect after %s (message=%s chat=%s waiting_on=%s): %v; continuing with local inventory", waited, messageID, chatID, reason, err)
				return
			}
			if reason == "prev" {
				logf("bots: inbound bus recovery queue clear after %s (message=%s chat=%s waiting_on=prev); resuming delivery", waited, messageID, chatID)
				return
			}
			logf("bots: inbound bus recovered after %s (message=%s chat=%s waiting_on=bus); resuming delivery", waited, messageID, chatID)
		},
	)
}

// WaitInboundBus gates an inbound worker using optional HubConnected/WaitHubConnected methods on host.
// When the bus is already connected and no earlier disconnected waiter is active, release is called immediately
// so normal turns are never serialized behind slow downloads. Returns canceled=true if ctx is already done.
func WaitInboundBus(
	ctx context.Context,
	gate *InboundBusGate,
	host any,
	prev <-chan struct{},
	release func(),
	timeout time.Duration,
	now func() time.Time,
	chatID, threadID, messageID string,
	logf func(string, ...any),
) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if now == nil {
		now = time.Now
	}
	if timeout <= 0 {
		timeout = DefaultInboundBusWait
	}
	deadline := now().Add(timeout)
	bh, ok := host.(interface {
		HubConnected() bool
		WaitHubConnected(context.Context) error
	})
	if !ok {
		release()
		return ctx.Err() != nil
	}
	waited, _ := gate.WaitReady(ctx, prev, bh.HubConnected, bh.WaitHubConnected, timeout, now, chatID, threadID, messageID, logf)
	if !waited {
		release()
	}
	if ctx.Err() != nil {
		release()
		return true
	}
	gate.setDeadline(messageID, deadline)
	return false
}

// RetryInbound retries fn with bounded delays using optional InboundSleep and HubConnected/WaitHubConnected hooks
// on host. When a retryable failure coincides with a disconnected hub bus (for example after a half-open TCP cut
// detected mid-call), the backoff waits for bus reconnection up to the remaining busWait budget before retrying.
func RetryInbound(
	ctx context.Context,
	host any,
	delays []time.Duration,
	busWait time.Duration,
	op string,
	isRetryable func(error) bool,
	logf func(string, ...any),
	fn func() error,
) error {
	baseSleep := SleepContext
	if sh, ok := host.(interface {
		InboundSleep(context.Context, time.Duration) error
	}); ok {
		baseSleep = sh.InboundSleep
	}
	bh, hasBus := host.(interface {
		HubConnected() bool
		WaitHubConnected(context.Context) error
	})
	if busWait <= 0 {
		busWait = DefaultInboundBusWait
	}
	busDeadline, ok := ctx.Value(inboundBusDeadlineKey{}).(time.Time)
	if !ok || busDeadline.IsZero() {
		busDeadline = time.Now().Add(busWait)
	}
	sleep := func(ctx context.Context, d time.Duration) error {
		if hasBus && !bh.HubConnected() {
			rem := time.Until(busDeadline)
			if rem > 0 {
				if logf != nil {
					logf("bots: %s bus disconnected during retry; waiting up to %s for reconnect", op, rem.Round(time.Millisecond))
				}
				wctx, cancel := context.WithTimeout(ctx, rem)
				werr := bh.WaitHubConnected(wctx)
				cancel()
				if werr == nil {
					return nil
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return nil
			}
		}
		return baseSleep(ctx, d)
	}
	return RetryTransient(ctx, delays, sleep, isRetryable, func(attempt int, delay time.Duration, err error) {
		if logf != nil {
			logf("bots: %s transient failure (attempt %d, retry in %s): %v", op, attempt, delay, err)
		}
	}, fn)
}

// ClassifyAndAlertInbound formats safe user-facing failure copy and invokes optional AlertLarkUndelivered on host.
func ClassifyAndAlertInbound(ctx context.Context, host any, lang i18n.Lang, chatID, threadID, messageID, space string, recorded bool, err error) string {
	text, code, alert := ClassifyInboundFailure(lang, err, recorded)
	if alert {
		if ah, ok := host.(interface {
			AlertLarkUndelivered(ctx context.Context, chatID, threadID, messageID, space, code string)
		}); ok {
			ah.AlertLarkUndelivered(ctx, chatID, threadID, messageID, space, code)
		}
	}
	return text
}

// BotAllowed returns a localized user-facing error when a chat target is disabled by feature switches.
func BotAllowed(l i18n.Lang, mainOn, agentsOn, isAgent bool) error {
	switch {
	case isAgent && !agentsOn:
		return WrapUserError("agents_off", i18n.T(l, "assistant-feishu.agents_off"))
	case !isAgent && !mainOn:
		if agentsOn {
			return WrapUserError("main_off_agents_on", i18n.T(l, "assistant-feishu.main_off_agents_on"))
		}
		return WrapUserError("chat_off", i18n.T(l, "assistant-feishu.chat_off"))
	}
	return nil
}

// ChannelTargetFromChat converts a chat target into the channels-page Target representation.
func ChannelTargetFromChat(cur assistantwire.ChatTarget) channel.Target {
	switch cur.Kind {
	case assistantwire.ChatPersona:
		if cur.SessionID == "" {
			return channel.Target{Kind: channel.TargetNew, MachineID: cur.MachineID}
		}
		return channel.Target{Kind: channel.TargetConversation, MachineID: cur.MachineID, SessionID: cur.SessionID}
	case assistantwire.ChatAgent:
		return channel.Target{Kind: channel.TargetAgent, MachineID: cur.MachineID, SessionID: cur.SessionID}
	default:
		return channel.Target{Kind: channel.TargetMain}
	}
}

// ChatTargetFromChannel converts a channels-page Target back to a chat target.
func ChatTargetFromChannel(target channel.Target) assistantwire.ChatTarget {
	switch target.Kind {
	case channel.TargetNew:
		return assistantwire.ChatTarget{Kind: assistantwire.ChatPersona}
	case channel.TargetConversation:
		return assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, MachineID: target.MachineID, SessionID: target.SessionID}
	default:
		return assistantwire.ChatTarget{Kind: assistantwire.ChatMain}
	}
}

// InboundHintDue rate-limits repeated thread hints per key to once every interval, bounded by keep entries.
func InboundHintDue(mu *sync.Mutex, hinted *map[string]time.Time, now time.Time, key string, every time.Duration, keep int) bool {
	mu.Lock()
	defer mu.Unlock()
	if at, ok := (*hinted)[key]; ok && now.Sub(at) < every {
		return false
	}
	if *hinted == nil {
		*hinted = map[string]time.Time{}
	}
	for k, at := range *hinted {
		if now.Sub(at) >= every {
			delete(*hinted, k)
		}
	}
	if len(*hinted) >= keep { // a flood of topics: the hints stop rather than the table grow
		return false
	}
	(*hinted)[key] = now
	return true
}

// SelectThreadRoutes filters candidate targets for a to-do topic, keeping those allowed, existing,
// and resolvable; when none remain it returns the last failure (or a localized ErrNoAssistantMachine).
func SelectThreadRoutes(
	lang i18n.Lang,
	candidates []assistantwire.ChatTarget,
	allowed func(assistantwire.ChatTarget) error,
	sessionExists func(string) bool,
	resolve func(assistantwire.ChatTarget) error,
) ([]assistantwire.ChatTarget, error) {
	var out []assistantwire.ChatTarget
	var last error
	for _, c := range candidates {
		if err := allowed(c); err != nil {
			last = err
			continue
		}
		if c.Kind == assistantwire.ChatPersona && !sessionExists(c.SessionID) {
			continue // A to-do outlives the conversation that opened it.
		}
		if err := resolve(c); err != nil {
			last = err
			continue
		}
		out = append(out, c)
	}
	if len(out) == 0 && last == nil {
		last = WrapLocalizedError(ErrNoAssistantMachine, i18n.T(lang, "assistant-feishu.no_assistant_machine"))
	}
	return out, last
}
