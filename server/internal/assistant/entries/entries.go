package entries

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/behaviorevents"
	"github.com/nwverse/persona/server/internal/assistant/memoryapp"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Ledger is the memory ledger as the manager database keeps it.
type Ledger interface {
	AppendAssistantEntry(context.Context, proto.AssistantEntry) (proto.AssistantEntry, error)
	ListAssistantEntries(context.Context, proto.AssistantEntriesParams, bool) (proto.AssistantEntriesResult, error)
	AssistantEntry(context.Context, string) (proto.AssistantEntry, error)
}

// DB is the store's ledger; nil without the manager database.
func (c *Component) DB() Ledger {
	st, _ := c.host.Store().(Ledger)
	return st
}

// localEntriesReader proves physical co-location through the same-user node
// socket. An old/offline node or an unknown owner machine never grants access.
func (c *Component) localEntriesReader(ctx context.Context) bool {
	owner := c.host.OwnerMachine(ctx)
	if owner == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	dial := c.dial
	if dial == nil {
		dial = nodeclient.DialInterruptible
	}
	raw, err := dial(ctx, nodeclient.Request{Kind: "ping"})
	var pong struct {
		Machine string `json:"machine_id"`
		OK      bool   `json:"ok"`
	}
	return err == nil && json.Unmarshal(raw, &pong) == nil && pong.OK && pong.Machine == owner
}

// List is a page of the ledger, personal entries included when personal is set; an invalid_params error for an
// invalid filter.
func (c *Component) List(ctx context.Context, p proto.AssistantEntriesParams, personal bool) (proto.AssistantEntriesResult, error) {
	if err := db.ValidateAssistantEntriesParams(&p); err != nil {
		return proto.AssistantEntriesResult{}, conversationsInvalid(assistantwire.MethodAssistantEntriesList, err.Error())
	}
	st := c.DB()
	if st == nil {
		return proto.AssistantEntriesResult{}, errors.New("entries require the manager database")
	}
	return st.ListAssistantEntries(ctx, p, personal)
}

// listEntriesForExtension filters ledger entries by the reading extension's trust and category grants (scene 6,
// #13548), scanning pages until p.Limit visible entries are gathered or the ledger ends so hidden entries neither
// produce short pages nor leak their IDs in the continuation cursor.
func (c *Component) listEntriesForExtension(ctx context.Context, p proto.AssistantEntriesParams, personal bool) (proto.AssistantEntriesResult, error) {
	if err := db.ValidateAssistantEntriesParams(&p); err != nil {
		return proto.AssistantEntriesResult{}, conversationsInvalid(assistantwire.MethodAssistantEntriesList, err.Error())
	}
	st := c.DB()
	if st == nil {
		return proto.AssistantEntriesResult{}, errors.New("entries require the manager database")
	}
	hides := c.host.ExtensionHidesEntry(ctx)
	out := proto.AssistantEntriesResult{Entries: []proto.AssistantEntry{}, After: p.After}
	batch := p
	batch.Limit = min(max(p.Limit+1, 51), 200)
	for {
		page, err := st.ListAssistantEntries(ctx, batch, personal)
		if err != nil {
			return proto.AssistantEntriesResult{}, err
		}
		for _, e := range page.Entries {
			if hides(e) {
				continue
			}
			if len(out.Entries) < p.Limit {
				out.Entries = append(out.Entries, e)
				continue
			}
			out.HasMore = true
			break
		}
		if out.HasMore || !page.HasMore || len(page.Entries) == 0 || page.After == batch.After {
			break
		}
		batch.After = page.After
	}
	if len(out.Entries) > 0 {
		out.After = db.EncodeAssistantEntriesCursor(out.Entries[len(out.Entries)-1])
	}
	return out, nil
}

// ExtensionEntries answers assistant.entries.list for the extension ctx names (none: a third party's with no grant).
func (c *Component) ExtensionEntries(ctx context.Context, p assistantwire.AssistantEntriesParams) (assistantwire.AssistantEntriesResult, error) {
	personal, err := c.extensionEntriesPersonal(ctx)
	if err != nil {
		return assistantwire.AssistantEntriesResult{}, err
	}
	if extID := assistantwire.EntriesReader(ctx); extID != "" {
		ctx = c.host.WithExtensionReader(ctx, extID)
	}
	return c.listEntriesForExtension(ctx, p, personal)
}

// MemoryDeliveries answers assistant.memory_deliveries.list for the authenticated extension in ctx. The id is
// transport identity, never a request field; memoryapp owns validation and retention.
func (c *Component) MemoryDeliveries(ctx context.Context, raw json.RawMessage) (proto.AssistantMemoryDeliveriesResult, error) {
	method := assistantwire.MethodAssistantMemoryDeliveriesList
	var p proto.AssistantMemoryDeliveriesParams
	if err := strictParams(method, raw, &p); err != nil {
		return proto.AssistantMemoryDeliveriesResult{}, err
	}
	if err := memoryapp.ValidateDeliveryParams(&p); err != nil {
		return proto.AssistantMemoryDeliveriesResult{}, conversationsInvalid(method, err.Error())
	}
	extID := assistantwire.EntriesReader(ctx)
	if extID == "" {
		data, _ := json.Marshal(map[string]string{"scope": extwire.ScopeAssistantEntriesRead})
		return proto.AssistantMemoryDeliveriesResult{}, &rpc.Error{Code: "permission_denied", Message: method + ": requires assistant.entries.read", Data: data}
	}
	st, ok := c.host.Store().(memoryapp.DeliveryStore)
	if !ok {
		return proto.AssistantMemoryDeliveriesResult{}, errors.New("memory delivery journal requires the manager database")
	}
	return memoryapp.QueryDeliveries(ctx, st, extID, p)
}

// Routes binds the ledger's routes: GET /api/v1/assistant/entries (with behavior_after, the behavior events) and POST
// /api/v1/assistant/entries/{id}/wrong.
func (c *Component) Routes() {
	c.host.Handle("GET /api/v1/assistant/entries", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("behavior_after") {
			behaviorevents.New(func() any { return c.host.Store() }, c.host.Logf).BehaviorEvents(w, r)
			return
		}
		p, err := entriesQuery(r)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		var out proto.AssistantEntriesResult
		if r.Header.Get(assistantwire.RoleHeader) == roleExtension {
			extID := r.Header.Get(assistantwire.ExtensionHeader)
			allowed, granted := c.ReadAccess(extID)
			if !allowed {
				body := apierr.CodeBody(w, http.StatusForbidden, "permission_denied", errors.New("assistant.entries.list requires assistant.entries.read"))
				body["scope"] = extwire.ScopeAssistantEntriesRead
				apierr.WriteBody(w, http.StatusForbidden, body)
				return
			}
			personal := granted || c.localEntriesReader(r.Context())
			out, err = c.listEntriesForExtension(c.host.WithExtensionReader(r.Context(), extID), p, personal)
		} else {
			out, err = c.List(r.Context(), p, true)
		}
		if err != nil {
			apierr.Call(w, err)
			return
		}
		apierr.WriteJSON(w, out)
	})
	c.host.Handle("POST /api/v1/assistant/entries/{id}/wrong", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("only the owner can mark an entry wrong"))
			return
		}
		e, err := c.markEntryWrong(r.Context(), r.PathValue("id"))
		if errors.Is(err, db.ErrEntryNotFound) {
			apierr.Write(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, db.ErrEntrySuperseded) {
			apierr.Write(w, http.StatusConflict, err)
			return
		}
		if err != nil {
			apierr.Write(w, http.StatusInternalServerError, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"entry": e})
	})
}

func entriesQuery(r *http.Request) (proto.AssistantEntriesParams, error) {
	var p proto.AssistantEntriesParams
	q := r.URL.Query()
	for k, values := range q {
		if len(values) != 1 {
			return p, errors.New("ledger parameters must occur once")
		}
		v := values[0]
		switch k {
		case "after":
			p.After = v
		case "limit":
			n, err := strconv.Atoi(v)
			if err != nil {
				return p, errors.New("invalid limit")
			}
			p.Limit = n
		case "by":
			p.By = v
		case "trust":
			p.Trust = v
		case "status":
			p.Status = proto.AssistantEntryStatus(v)
		case "tag":
			p.Tag = v
		case "type":
			p.Type = proto.AssistantEntryType(v)
		case "scope":
			if err := strictParams("scope", json.RawMessage(v), &p.Scope); err != nil {
				return p, err
			}
		default:
			return p, errors.New("unknown ledger parameter")
		}
	}
	return p, db.ValidateAssistantEntriesParams(&p)
}

// A wrong mark is an immutable copy pointing to its predecessor. The event names
// the rejected predecessor as well as the new record so consumers retain both.
func (c *Component) markEntryWrong(ctx context.Context, id string) (proto.AssistantEntry, error) {
	st := c.DB()
	if st == nil {
		return proto.AssistantEntry{}, errors.New("entries require the manager database")
	}
	e, err := st.AssistantEntry(ctx, id)
	if err != nil {
		return e, err
	}
	e.ID = proto.AssistantEntryID("entry_wrong_" + id)
	e.Supersedes = id
	e.Status = "wrong"
	e.At = time.Time{}
	e, err = st.AppendAssistantEntry(ctx, e)
	if err != nil {
		return e, err
	}
	if publisher, ok := c.host.Hub().(eventPublisher); ok {
		if err := publisher.EntriesEvent(assistantwire.EventAssistantEntriesChanged, assistantwire.AssistantEntriesChanged{ID: id, RecordID: string(e.ID), Status: "wrong", Personal: e.Scope.Personal}); err != nil {
			c.host.Logf("entries: change notification could not be delivered")
		}
	}
	return e, nil
}

// eventPublisher is the hub's notice of a ledger change (the root's BusHub.EntriesEvent).
type eventPublisher interface{ EntriesEvent(string, any) error }

// The hub supplies the authenticated extension ID; this live registry lookup is
// deliberately separate from the token's initial scope snapshot.
type readAuthorizer interface{ EntriesReadAccess(string) (bool, bool) }

// ReadAccess is whether extension id's live grant reads the ledger, and whether it reads personal entries; false for
// an empty id or a hub that does not tell.
func (c *Component) ReadAccess(id string) (bool, bool) {
	if id == "" {
		return false, false
	}
	if a, ok := c.host.Hub().(readAuthorizer); ok {
		return a.EntriesReadAccess(id)
	}
	return false, false
}
func (c *Component) extensionEntriesPersonal(ctx context.Context) (bool, error) {
	id := assistantwire.EntriesReader(ctx)
	if id == "" {
		return c.localEntriesReader(ctx), nil
	}
	allowed, personal := c.ReadAccess(id)
	if !allowed {
		data, _ := json.Marshal(map[string]string{"scope": extwire.ScopeAssistantEntriesRead})
		return false, &rpc.Error{Code: "permission_denied", Message: "assistant.entries.list requires assistant.entries.read", Data: data}
	}
	return personal || c.localEntriesReader(ctx), nil
}
