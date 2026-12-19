package seam_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// item and answer are a bus method's params and reply as a module types them.
type item struct {
	ID string `json:"id"`
}

type answer struct {
	Text string `json:"text"`
	OK   bool   `json:"ok"`
}

func echo(_ context.Context, p item) (answer, error) { return answer{Text: p.ID, OK: true}, nil }

func TestBusMethodNames(t *testing.T) {
	for _, name := range []string{assistantwire.MethodInboxItem, assistantwire.MethodInboxRepoMutes} {
		seam.NewBusMethod(name, echo)
	}
	raises(t, "seam.NewBusMethod: a bus method name is not empty", func() { seam.NewBusMethod("", echo) })
	for _, name := range []string{"inbox", "Inbox.item", "inbox..item", ".inbox", "inbox.", "inbox.repo-mutes",
		"inbox.2fa", "inbox item", "inbox/item", "inbox.ítem"} {
		raises(t, "is no bus method name", func() { seam.NewBusMethod(name, echo) })
	}
	// Well-formed names no domain lists as a module's: the central dispatch's own (BusHub.request's, the extension
	// manager's, the devices'), and names nobody answers yet.
	for _, name := range []string{assistantwire.MethodHTTP, assistantwire.MethodExtensionEvent, extwire.MethodAccept,
		devicewire.MethodHoldStart, "agents.closeout.brief", "kb.day2", "inbox.collect"} {
		raises(t, "seam.NewBusMethod: "+strconv.Quote(name)+" is no module's bus method", func() {
			seam.NewBusMethod(name, echo)
		})
	}
	raises(t, `seam.NewBusMethod: "inbox.item" has no function`, func() {
		seam.NewBusMethod[item, answer]("inbox.item", nil)
	})
	// A raw method takes the names a decoded one takes, with the same checks.
	raw := func(context.Context, json.RawMessage) (answer, error) { return answer{}, nil }
	seam.NewRawBusMethod(assistantwire.MethodKBList, raw)
	raises(t, "seam.NewRawBusMethod: a bus method name is not empty", func() { seam.NewRawBusMethod("", raw) })
	raises(t, "seam.NewRawBusMethod: \"kb.List\" is no bus method name", func() { seam.NewRawBusMethod("kb.List", raw) })
	raises(t, "seam.NewRawBusMethod: \"http.request\" is no module's bus method", func() {
		seam.NewRawBusMethod(assistantwire.MethodHTTP, raw)
	})
	raises(t, `seam.NewRawBusMethod: "kb.list" has no function`, func() {
		seam.NewRawBusMethod[answer](assistantwire.MethodKBList, nil)
	})
}

func TestABusMethodIsRegisteredOnce(t *testing.T) {
	reg := newPorts().registry()
	reg.Register(named("inbox", func(k seam.Kernel) {
		k.Bus(seam.NewBusMethod("inbox.item", echo))
		raises(t, `seam.Kernel.Bus: "inbox.item" is registered twice, by "inbox" and "inbox"`, func() {
			k.Bus(seam.NewBusMethod("inbox.item", echo))
		})
		raises(t, "seam.Kernel.Bus: a BusMethod comes from NewBusMethod or NewRawBusMethod", func() { k.Bus(seam.BusMethod{}) })
		raises(t, `seam.Kernel.Bus: "inbox.item" is registered twice`, func() {
			k.Bus(seam.NewRawBusMethod("inbox.item", func(context.Context, json.RawMessage) (answer, error) { return answer{}, nil }))
		})
	}))
	reg.Register(named("saved", func(k seam.Kernel) {
		raises(t, `seam.Kernel.Bus: "inbox.item" is registered twice, by "inbox" and "saved"`, func() {
			k.Bus(seam.NewBusMethod("inbox.item", echo))
		})
	}))
}

// A bus method decodes its params into P once, as encoding/json does: a field P lacks is ignored, so a newer peer's
// extra field does not break an older manager. Its reply is encoded as the bus encodes answers.
func TestABusMethodAnswers(t *testing.T) {
	calls := 0
	reg := newPorts().registry()
	reg.Register(named("inbox", func(k seam.Kernel) {
		k.Bus(seam.NewBusMethod("inbox.item", func(ctx context.Context, p item) (answer, error) {
			calls++
			return echo(ctx, p)
		}))
		k.Bus(seam.NewBusMethod("inbox.forget", func(context.Context, item) (answer, error) {
			return answer{}, errors.New("the store is down")
		}))
	}))
	reg.Seal()
	ctx := context.Background()
	reply, ok, err := reg.Answer(ctx, "inbox.item", json.RawMessage(`{"id":"<a&b>","from_a_newer_peer":1}`))
	if !ok || err != nil || string(reply) != `{"text":"<a&b>","ok":true}` || calls != 1 {
		t.Errorf("Answer = %s, %v, %v after %d calls; want the reply with < > & as they are, from one call", reply, ok, err, calls)
	}
	_, ok, err = reg.Answer(ctx, "inbox.item", json.RawMessage(`{"id":3}`))
	var bad *rpc.Error
	if !ok || !errors.As(err, &bad) || bad.Code != bus.CodeInvalidParams || !strings.HasPrefix(bad.Message, "inbox.item: ") {
		t.Errorf("params that do not decode: %v, %v; want invalid_params naming the method", ok, err)
	}
	if calls != 1 {
		t.Errorf("params that do not decode reached the method (%d calls)", calls)
	}
	if reply, ok, err := reg.Answer(ctx, "inbox.forget", json.RawMessage(`{}`)); !ok || reply != nil || err == nil ||
		err.Error() != "the store is down" {
		t.Errorf("a method's error: %s, %v, %v; want it as the method returned it", reply, ok, err)
	}
	if reply, ok, err := reg.Answer(ctx, "inbox.mutes", json.RawMessage(`{}`)); ok || reply != nil || err != nil {
		t.Errorf("a method nobody registered: %s, %v, %v; want ok false for the caller's own cases", reply, ok, err)
	}
	var zero seam.Registry
	raises(t, "seam.Registry.Answer: a Registry comes from NewRegistry", func() {
		_, _, _ = zero.Answer(ctx, "inbox.item", nil)
	})
}

func TestTypedBusMethodAnswers(t *testing.T) {
	var id assistantwire.InboxMuteID
	var handlerErr error
	reg := newPorts().registry()
	reg.Register(named("inbox", func(k seam.Kernel) {
		k.Bus(seam.NewTypedBusMethod(assistantwire.InboxUnmuteMethod, func(_ context.Context, p assistantwire.InboxUnmuteParams) (assistantwire.InboxAck, error) {
			id = p.ID
			return assistantwire.InboxAck{}, handlerErr
		}))
	}))
	reg.Seal()
	ctx := context.Background()
	params := json.RawMessage(`{"id":"m1","from_a_newer_peer":true}`)
	reply, ok, err := reg.Answer(ctx, assistantwire.MethodInboxUnmute, params)
	if !ok || err != nil || id != "m1" || string(reply) != `{}` {
		t.Fatalf("Answer = %s, %v, %v with id %q, want {} for m1", reply, ok, err, id)
	}
	handlerErr = &rpc.Error{Code: assistantwire.CodeInboxUnavailable, Message: "the store is down"}
	if reply, ok, err := reg.Answer(ctx, assistantwire.MethodInboxUnmute, params); !ok || reply != nil || err != handlerErr {
		t.Errorf("Answer = %s, %v, %v, want the original RPC error", reply, ok, err)
	}
}

// A raw bus method is handed the call's params as they came, so it decodes them as strictly as its module's own entry
// does and answers what it refuses with its own error; its reply is encoded as a decoded method's is.
func TestARawBusMethodDecodesItsOwnParams(t *testing.T) {
	var got []string
	strict := func(_ context.Context, params json.RawMessage) (assistantwire.KBContextResult, error) {
		got = append(got, string(params))
		d := json.NewDecoder(strings.NewReader(string(params)))
		d.DisallowUnknownFields()
		var p assistantwire.KBContextParams
		if err := d.Decode(&p); err != nil {
			return assistantwire.KBContextResult{}, &rpc.Error{Code: bus.CodeInvalidParams, Message: "kb.context: " + err.Error()}
		}
		return assistantwire.KBContextResult{}, nil
	}
	reg := newPorts().registry()
	reg.Register(named("knowledge", func(k seam.Kernel) {
		k.Bus(seam.NewTypedRawBusMethod(assistantwire.KBContextMethod, strict))
	}))
	reg.Seal()
	ctx := context.Background()
	if reply, ok, err := reg.Answer(ctx, assistantwire.MethodKBContext, json.RawMessage(`{"chat_id":"<c&d>"}`)); !ok ||
		err != nil || string(reply) != `{"context":null}` {
		t.Errorf("Answer = %s, %v, %v; want the method's reply, encoded", reply, ok, err)
	}
	_, ok, err := reg.Answer(ctx, assistantwire.MethodKBContext, json.RawMessage(`{"chat_id":"c","from_a_newer_peer":1}`))
	var bad *rpc.Error
	if !ok || !errors.As(err, &bad) || bad.Code != bus.CodeInvalidParams || !strings.Contains(bad.Message, "unknown field") {
		t.Errorf("a field the method refuses: %v, %v; want the method's own invalid_params", ok, err)
	}
	if want := []string{`{"chat_id":"<c&d>"}`, `{"chat_id":"c","from_a_newer_peer":1}`}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("the method was handed %q, want the params as they came, %q", got, want)
	}
}

// A module's bus event is taken with its params as they came, by the module that registered it, once; an event no
// module registered is the caller's.
func TestABusEventIsTakenByItsModule(t *testing.T) {
	var took []string
	reg := newPorts().registry()
	reg.Register(named("knowledge", func(k seam.Kernel) {
		k.Event(seam.NewBusEvent(assistantwire.EventKBKick, func(_ context.Context, params json.RawMessage) error {
			took = append(took, "kick "+string(params))
			return nil
		}))
		k.Event(seam.NewBusEvent(assistantwire.EventKBAgentTurn, func(context.Context, json.RawMessage) error {
			return errors.New("the turn does not decode")
		}))
		raises(t, `seam.Kernel.Event: "kb.kick" is registered twice, by "knowledge" and "knowledge"`, func() {
			k.Event(seam.NewBusEvent(assistantwire.EventKBKick, func(context.Context, json.RawMessage) error { return nil }))
		})
		raises(t, "seam.Kernel.Event: a BusEvent comes from NewBusEvent", func() { k.Event(seam.BusEvent{}) })
	}))
	reg.Register(named("inbox", func(k seam.Kernel) {
		raises(t, `seam.Kernel.Event: "kb.kick" is registered twice, by "knowledge" and "inbox"`, func() {
			k.Event(seam.NewBusEvent(assistantwire.EventKBKick, func(context.Context, json.RawMessage) error { return nil }))
		})
	}))
	reg.Seal()
	ctx := context.Background()
	if ok, err := reg.Event(ctx, assistantwire.EventKBKick, json.RawMessage(`{"connector":"<a&b>"}`)); !ok || err != nil ||
		strings.Join(took, ",") != `kick {"connector":"<a&b>"}` {
		t.Errorf("Event = %v, %v, took %q; want the params as they came, once", ok, err, took)
	}
	if ok, err := reg.Event(ctx, assistantwire.EventKBAgentTurn, nil); !ok || err == nil || err.Error() != "the turn does not decode" {
		t.Errorf("an event's error: %v, %v; want it as the module returned it", ok, err)
	}
	if ok, err := reg.Event(ctx, assistantwire.EventUserSpoke, nil); ok || err != nil {
		t.Errorf("an event no module registered: %v, %v; want ok false for the caller's own cases", ok, err)
	}
	var none *seam.Registry
	raises(t, "seam.Registry.Event: a Registry comes from NewRegistry", func() { _, _ = none.Event(ctx, assistantwire.EventKBKick, nil) })
}

func TestBusEventNames(t *testing.T) {
	take := func(context.Context, json.RawMessage) error { return nil }
	seam.NewBusEvent(assistantwire.EventKBAgentTurn, take)
	raises(t, "seam.NewBusEvent: a bus event name is not empty", func() { seam.NewBusEvent("", take) })
	for _, name := range []string{"kb", "KB.kick", "kb..kick", "kb.kick.", "kb.kick-off"} {
		raises(t, "is no bus event name", func() { seam.NewBusEvent(name, take) })
	}
	// Well-formed names no domain lists as a module's event: BusHub.event's own, and a method's.
	for _, name := range []string{assistantwire.EventUserSpoke, assistantwire.EventClients, assistantwire.MethodKBList} {
		raises(t, "seam.NewBusEvent: "+strconv.Quote(name)+" is no module's bus event", func() { seam.NewBusEvent(name, take) })
	}
	raises(t, `seam.NewBusEvent: "kb.kick" has no function`, func() { seam.NewBusEvent(assistantwire.EventKBKick, nil) })
}
