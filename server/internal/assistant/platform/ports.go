package platform

import (
	"net/http"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The ports: a capability two or more components already ask for with an identical signature, named once here so
// each Host embeds it instead of restating it in its own words (#24453). A port is never a way to make one
// component's Host narrower: a capability only one component wants stays in that component's Host, because moving it
// here would widen the surface every component sees to make one number fall. #24451 caps both a Host's width and
// this package's own surface, so a port that held one component's wish would spend the budget of both.
//
// A port is implemented by the root's *Service (platform_host.go) and faked by platformtest.FakeBase, as Base is;
// nothing else implements one. Like Base, a port declares no behaviour of its own.

// Routes is the assistant's HTTP mux, as a component reaches it: a component serves its own routes among the ones the
// hub relays. The root's *Service implements it; availability, models, schedule and views ask for it.
type Routes interface {
	// Handle serves pattern with fn, among the routes the hub relays.
	Handle(pattern string, fn http.HandlerFunc)
}

// SessionLookup is one session as its machine lists it, read from what the assistant already holds (no call to the
// machine): the row raw as the fleet last listed it, or the row with the assistant's own decorations on it (a
// deleted or archived conversation included). The root's *Service implements it; availability, models and schedule
// ask for the raw row, schedule and views for the decorated one.
type SessionLookup interface {
	// NodeSession is machine's session id as the fleet last listed it; false when it lists none.
	NodeSession(machine string, id string) (proto.Session, bool)
	// DecoratedSession is machine's session sid with the assistant's decorations on it; false when there is none.
	DecoratedSession(machine string, sid string) (proto.Session, bool)
}

// Request is what the request in front of the assistant says. It holds one method today: FullRole left every Host in
// #24453 (it is a pure function of the request, requestrole.Full), and the language is what is left that needs the
// assistant. A second method joins it rather than a port of its own. The root's *Service implements it; models and
// schedule ask for it.
type Request interface {
	// RequestLang is the language r asks for (its context, then its header), else the user's.
	RequestLang(r *http.Request) i18n.Lang
}
