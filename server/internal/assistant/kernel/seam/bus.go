package seam

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/rpc"
)

// BusMethod is one bus method a module answers: its name and how it answers. The zero BusMethod is no method; only
// NewBusMethod and NewRawBusMethod make one.
type BusMethod struct {
	name   string
	answer func(ctx context.Context, params json.RawMessage) (json.RawMessage, error)
}

// NewBusMethod is the bus method name, answered by fn. The call's params are decoded into a P once, as encoding/json
// decodes (a field P lacks is ignored), and a body that does not decode is answered invalid_params, as BusHub.request
// answers one; fn's reply is encoded as the bus encodes answers (< > & left as they are). An empty name, a name that
// is not lower-case words joined by dots ("inbox.repo_mutes"), a name no domain lists as a module's
// (assistantwire.IsModuleMethod), or a nil fn is a defect. The list keeps a module off the names the central dispatch
// answers (BusHub.request's own cases, the extension manager's and the devices'), and archguard's
// TestModuleBusMethodsAreNoCentralCase keeps those names off the list.
func NewBusMethod[P, R any](name string, fn func(context.Context, P) (R, error)) BusMethod {
	const op = "seam.NewBusMethod"
	busMethodName(op, name)
	if fn == nil {
		defect.Raise(op, strconv.Quote(name)+" has no function")
	}
	return BusMethod{name: name, answer: func(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
		var p P
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &rpc.Error{Code: bus.CodeInvalidParams, Message: name + ": " + err.Error()}
		}
		return reply(fn(ctx, p))
	}}
}

// NewRawBusMethod is the bus method name, answered by fn with the call's params as they came: for a module whose
// calls are decoded the way an entry of its own decodes them, which NewBusMethod's decoder would loosen (the knowledge
// base's DecodeParams, which it shares with the apps' and MCP's entry, refuses a field the params type lacks, more
// than 1 MiB and more than one object). fn answers the params it refuses itself (invalid_params, as a rule); its reply
// is encoded as NewBusMethod's is. What NewBusMethod refuses is a defect here too.
func NewRawBusMethod[R any](name string, fn func(ctx context.Context, params json.RawMessage) (R, error)) BusMethod {
	const op = "seam.NewRawBusMethod"
	busMethodName(op, name)
	if fn == nil {
		defect.Raise(op, strconv.Quote(name)+" has no function")
	}
	return BusMethod{name: name, answer: func(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
		return reply(fn(ctx, params))
	}}
}

// NewTypedRawBusMethod binds a module handler that decodes its own params to the reply type of a bus method
// descriptor (NewRawBusMethod).
func NewTypedRawBusMethod[P, R any](m buswire.Method[P, R], fn func(context.Context, json.RawMessage) (R, error)) BusMethod {
	return NewRawBusMethod(m.Name, fn)
}

// busMethodName raises op's defect unless name is a bus method name a domain lists as a module's (NewBusMethod).
func busMethodName(op, name string) {
	if name == "" {
		defect.Raise(op, "a bus method name is not empty")
	}
	if !dotted(name) {
		defect.Raise(op, strconv.Quote(name)+" is no bus method name: lower-case words of [a-z0-9_] joined by dots, "+
			"as \"inbox.repo_mutes\"")
	}
	if !assistantwire.IsModuleMethod(name) {
		defect.Raise(op, strconv.Quote(name)+" is no module's bus method: a name no domain lists is the central "+
			"dispatch's (BusHub.request's cases, the extension manager's, the devices'); list a module's own from an "+
			"init() in its domain's file, assistantwire/<domain>.go, func init() { addModuleMethods(…) }, as "+
			"inbox_bus.go does")
	}
}

// reply is a module's reply to a bus call, encoded as the bus writes an answer; a module's error is the answer
// instead.
func reply[R any](r R, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	return encode(r)
}

// NewTypedBusMethod binds a module handler to the request and reply types of a bus method descriptor.
func NewTypedBusMethod[P, R any](m buswire.Method[P, R], fn func(context.Context, P) (R, error)) BusMethod {
	return NewBusMethod(m.Name, fn)
}

// dotted says whether name is two or more words of [a-z0-9_], each starting with a letter, joined by single dots.
func dotted(name string) bool {
	words, start := 0, true
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c == '.':
			if start {
				return false
			}
			start = true
		case start && c >= 'a' && c <= 'z':
			start = false
			words++
		case !start && (c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_'):
		default:
			return false
		}
	}
	return !start && words >= 2
}

// encode is v as the bus writes an answer (internal/rpc's marshal): JSON with < > & as they are and no newline, so a
// reply a module returns reaches the hub with the bytes it had when package assistant returned it itself.
func encode(v any) (json.RawMessage, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

func (m BusMethod) made(op string) {
	if m.answer == nil {
		defect.Raise(op, "a BusMethod comes from NewBusMethod or NewRawBusMethod")
	}
}

// Bus answers m's calls once BusHub.request has found none of its own cases for them (Registry.Answer). A zero
// BusMethod, a name another module registered, or a call after Seal is a defect.
func (k Kernel) Bus(m BusMethod) {
	const op = "seam.Kernel.Bus"
	reg := k.registry(op)
	reg.open(op)
	m.made(op)
	if owner, taken := reg.methods[m.name]; taken {
		defect.Raise(op, strconv.Quote(m.name)+" is registered twice, by "+strconv.Quote(owner.module.moduleName)+" and "+
			strconv.Quote(k.module.moduleName))
	}
	reg.methods[m.name] = registeredMethod{module: k.module, method: m}
}

// registeredMethod is a bus method and the module that registered it.
type registeredMethod struct {
	module ModuleName
	method BusMethod
}

// Answer answers the bus method name with params when a module registered it: ok is false when none did, and the
// caller goes on to its own. The reply is the method's answer, encoded; err is its error, or invalid_params for params
// that do not decode.
func (r *Registry) Answer(ctx context.Context, name string, params json.RawMessage) (reply json.RawMessage, ok bool, err error) {
	r.made("seam.Registry.Answer")
	m, ok := r.methods[name]
	if !ok {
		return nil, false, nil
	}
	reply, err = m.method.answer(ctx, params)
	return reply, true, err
}

// BusEvent is one of the hub's events a module takes: its name and what the module does with one. The zero BusEvent
// is no event; only NewBusEvent makes one.
type BusEvent struct {
	name string
	take func(ctx context.Context, params json.RawMessage) error
}

// NewBusEvent is the hub's event name, taken by fn with its params as they came: fn decodes them itself (an older
// hub's may carry fewer fields, or none), and its error is logged with the event's name, as an error of BusHub.event's
// own cases is. An empty name, one that is not lower-case words joined by dots ("kb.kick"), a name no domain lists as
// a module's event (assistantwire.IsModuleEvent), or a nil fn is a defect. The list keeps a module off the events
// BusHub.event takes itself, and archguard's TestModuleBusEventsAreNoCentralCase keeps those names off the list.
func NewBusEvent(name string, fn func(ctx context.Context, params json.RawMessage) error) BusEvent {
	const op = "seam.NewBusEvent"
	if name == "" {
		defect.Raise(op, "a bus event name is not empty")
	}
	if !dotted(name) {
		defect.Raise(op, strconv.Quote(name)+" is no bus event name: lower-case words of [a-z0-9_] joined by dots, "+
			"as \"kb.kick\"")
	}
	if !assistantwire.IsModuleEvent(name) {
		defect.Raise(op, strconv.Quote(name)+" is no module's bus event: a name no domain lists is BusHub.event's; "+
			"list a module's own from an init() in its domain's file, assistantwire/<domain>.go, func init() { "+
			"addModuleEvents(…) }, as kb.go does")
	}
	if fn == nil {
		defect.Raise(op, strconv.Quote(name)+" has no function")
	}
	return BusEvent{name: name, take: fn}
}

// Event takes e's events once BusHub.event has found none of its own cases for them (Registry.Event). A zero
// BusEvent, a name another module registered, or a call after Seal is a defect.
func (k Kernel) Event(e BusEvent) {
	const op = "seam.Kernel.Event"
	reg := k.registry(op)
	reg.open(op)
	if e.take == nil {
		defect.Raise(op, "a BusEvent comes from NewBusEvent")
	}
	if owner, taken := reg.events[e.name]; taken {
		defect.Raise(op, strconv.Quote(e.name)+" is registered twice, by "+strconv.Quote(owner.module.moduleName)+" and "+
			strconv.Quote(k.module.moduleName))
	}
	reg.events[e.name] = registeredEvent{module: k.module, event: e}
}

// registeredEvent is a bus event and the module that registered it.
type registeredEvent struct {
	module ModuleName
	event  BusEvent
}

// Event has the module that registered the event name take it with params: ok is false when none did, and the
// caller goes on to its own. err is the module's.
func (r *Registry) Event(ctx context.Context, name string, params json.RawMessage) (ok bool, err error) {
	r.made("seam.Registry.Event")
	e, ok := r.events[name]
	if !ok {
		return false, nil
	}
	return true, e.event.take(ctx, params)
}
