package tonecards

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Request answers the style.* calls an extension makes, relayed by the extension manager after it checked the
// extension's grant (style.read for resolve and current, style.write for propose and proposal) and put its id on ctx
// (assistantwire.WithToneCaller); false for any other method.
func (c *Component) Request(ctx context.Context, method string, params json.RawMessage) (any, bool, error) {
	switch method {
	case assistantwire.MethodStyleResolve:
		var place assistantwire.TonePlace
		if err := strictParams(method, params, &place); err != nil {
			return nil, true, err
		}
		if err := placeValid(place); err != nil {
			return nil, true, err
		}
		return c.Resolve(ctx, place), true, nil
	case assistantwire.MethodStyleCurrent:
		var q assistantwire.ToneCurrentQuery
		if err := strictParams(method, params, &q); err != nil {
			return nil, true, err
		}
		set, err := c.Current(ctx, q.Revision)
		return set, true, err
	case assistantwire.MethodStylePropose:
		var p assistantwire.ToneProposal
		if err := strictParams(method, params, &p); err != nil {
			return nil, true, err
		}
		if err := c.heldBack(assistantwire.ToneCaller(ctx)); err != nil {
			return nil, true, err
		}
		ask, err := c.Plan(ctx, assistantwire.ToneCaller(ctx), p)
		if err != nil {
			return nil, true, err
		}
		id, err := c.host.AskOwner(ctx, ask)
		if err != nil {
			return nil, true, err
		}
		return assistantwire.ToneProposalStatus{Approval: id, State: assistantwire.ToneProposalPending}, true, nil
	case assistantwire.MethodStyleProposal:
		var q assistantwire.ToneProposalQuery
		if err := strictParams(method, params, &q); err != nil {
			return nil, true, err
		}
		if q.Approval == "" {
			return nil, true, &rpc.Error{Code: bus.CodeInvalidParams, Message: method + ": approval_id is required"}
		}
		status, err := c.host.Proposal(ctx, q.Approval)
		return status, true, err
	}
	return nil, false, nil
}

// ServeResolve is GET /api/v1/style/resolve for voice and other full-token programs: the place in query parameters
// (surface, audience, channel, setting, conversation, contact, lang, and the setting's signals chat, members,
// owner_days and reach), the resolution as JSON. The root checks who may call it.
func (c *Component) ServeResolve(w http.ResponseWriter, r *http.Request) {
	place, err := placeFromQuery(r)
	if err == nil {
		err = placeValid(place)
	}
	if err != nil {
		apierr.WriteCode(w, http.StatusBadRequest, assistantwire.CodeToneInvalid, err)
		return
	}
	apierr.WriteJSON(w, c.Resolve(r.Context(), place))
}

// placeFromQuery reads a place from r's query, refusing a parameter it does not know or one given twice.
func placeFromQuery(r *http.Request) (assistantwire.TonePlace, error) {
	var place assistantwire.TonePlace
	for key, values := range r.URL.Query() {
		if len(values) != 1 {
			return place, toneInvalid(key + " is given more than once")
		}
		v := values[0]
		switch key {
		case "surface":
			place.Surface = assistantwire.ToneSurface(v)
		case "audience":
			place.Audience = assistantwire.ToneAudience(v)
		case "channel":
			place.Channel = assistantwire.ToneChannel(v)
		case "setting":
			place.Setting = assistantwire.ToneSetting(v)
		case "conversation":
			place.Conversation = assistantwire.ToneConversation(v)
		case "contact":
			place.Contact = assistantwire.ToneContact(v)
		case "lang":
			place.Lang = assistantwire.ToneLang(v)
		case "chat":
			place.Signals.Chat = assistantwire.ToneChatShape(v)
		case "reach":
			place.Signals.Reach = assistantwire.ToneReach(v)
		case "members", "owner_days":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return place, toneInvalid(key + " must be a whole number, zero or more")
			}
			if key == "members" {
				place.Signals.Members = &n
			} else {
				place.Signals.OwnerDays = &n
			}
		default:
			return place, toneInvalid("unknown parameter " + key)
		}
	}
	return place, nil
}

// placeValid refuses a place a caller got wrong, which Resolve would only resolve to no card: an unknown or missing
// surface, an unknown audience, setting, language, chat shape or reach, a negative count, a reference too long.
func placeValid(p assistantwire.TonePlace) error {
	switch {
	case !p.Surface.Valid():
		return toneInvalid("unknown surface " + strconv.Quote(string(p.Surface)))
	case p.Audience != "" && !p.Audience.Valid():
		return toneInvalid("unknown audience " + strconv.Quote(string(p.Audience)))
	case p.Setting != "" && !p.Setting.Valid():
		return toneInvalid("unknown setting " + strconv.Quote(string(p.Setting)))
	case p.Lang != "" && !p.Lang.Valid():
		return toneInvalid("unknown lang " + strconv.Quote(string(p.Lang)))
	case !p.Signals.Chat.Valid():
		return toneInvalid("unknown chat " + strconv.Quote(string(p.Signals.Chat)))
	case !p.Signals.Reach.Valid():
		return toneInvalid("unknown reach " + strconv.Quote(string(p.Signals.Reach)))
	case p.Signals.Members != nil && *p.Signals.Members < 0, p.Signals.OwnerDays != nil && *p.Signals.OwnerDays < 0:
		return toneInvalid("members and owner_days must be zero or more")
	}
	for _, ref := range []string{string(p.Channel), string(p.Conversation), string(p.Contact)} {
		if ref != "" && !refValid(ref) {
			return toneInvalid("a channel, conversation or contact reference is not valid")
		}
	}
	return nil
}

// strictParams decodes a call's params into out, refusing a field out does not have and anything after the value.
func strictParams(method string, raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return &rpc.Error{Code: bus.CodeInvalidParams, Message: method + ": " + err.Error()}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return &rpc.Error{Code: bus.CodeInvalidParams, Message: method + ": params hold more than one value"}
	}
	return nil
}

func toneInvalid(message string) error {
	return &rpc.Error{Code: assistantwire.CodeToneInvalid, Message: message}
}

func toneConflict(message string) error {
	return &rpc.Error{Code: assistantwire.CodeToneConflict, Message: message}
}

func errUnavailable() error {
	return &rpc.Error{Code: bus.CodeStoreUnavailable, Message: "tone cards are not available before the assistant has its database"}
}

func notFound(rev assistantwire.ToneRevision) error {
	return &rpc.Error{Code: "not_found", Message: "there is no tone card revision " + itoa(int64(rev))}
}

func itoa[N ~int | ~int64](n N) string { return strconv.FormatInt(int64(n), 10) }

// coded is a tone card adapter failure as the caller gets it: the adapter's own *rpc.Error (tone_conflict or
// tone_invalid), anything else as tone_invalid.
func coded(err error) error {
	var e *rpc.Error
	if errors.As(err, &e) {
		return err
	}
	return toneInvalid(err.Error())
}
