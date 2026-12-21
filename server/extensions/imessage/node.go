package imessage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/extensions/imessage/reader"
)

// ServeReader answers the built-in reader protocol. A nil reader is a computer without Messages.
func ServeReader(ctx context.Context, r *reader.Reader, method string, params json.RawMessage) (any, error) {
	return read(ctx, r, method, params, false)
}

func read(ctx context.Context, r *reader.Reader, method string, params json.RawMessage, packaged bool) (any, error) {
	var p struct {
		ID     string `json:"id"`
		Chat   string `json:"chat"`
		Before string `json:"before"`
		Limit  int    `json:"limit"`
		Cursor string `json:"cursor"`
		Query  string `json:"query"`
		Days   int    `json:"days"` // connector.changes: where the first page starts; connector.search: how far back
		Keep   string `json:"keep"` // contacts (default) | all
	}
	if raw := bytes.TrimSpace(params); len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &ext.Error{Message: "invalid parameters"}
		}
	}
	switch method {
	case "connector.list":
		type entry struct {
			ID string `json:"id"`
			reader.Status
		}
		list := []entry{}
		if r != nil {
			list = append(list, entry{ID: reader.ID, Status: r.Status(ctx)})
		}
		return map[string]any{"connectors": list}, nil
	case "connector.chats", "connector.older", "connector.changes", "connector.search":
	default:
		return nil, &ext.Error{Message: "unknown method " + method}
	}
	if r == nil || p.ID != reader.ID {
		return nil, &ext.Error{Message: "no connector " + p.ID + " on this machine"}
	}
	if p.Keep != "" && p.Keep != reader.KeepContacts && p.Keep != reader.KeepAll {
		return nil, &ext.Error{Message: "invalid parameters"}
	}
	// The host requests unfiltered pages only for the owner's Messages view.
	// Package calls through nodes.call are restricted to contacts by the host.
	ownerPage := (method == "connector.chats" || method == "connector.older") && p.Keep == ""
	if packaged && !ownerPage && p.Keep != reader.KeepContacts {
		return nil, &ext.Error{Code: wire.ErrorCodePermissionDenied, Message: "expected a contacts-only read"}
	}
	if p.Days <= 0 {
		p.Days = 30 // the first page of changes: a month back
		if method == "connector.search" {
			p.Days = 365
		}
	} else if p.Days > 36500 {
		p.Days = 36500
	}
	since := time.Now().AddDate(0, 0, -p.Days)
	var res any
	var err error
	switch method {
	case "connector.chats": // keep is empty for the app's own view: every conversation
		res, err = r.Chats(ctx, p.Limit, p.Before, p.Keep)
	case "connector.older":
		res, err = r.Messages(ctx, p.Chat, p.Limit, p.Before, p.Keep)
	case "connector.changes":
		res, err = r.Changes(ctx, p.Cursor, p.Limit, since, p.Keep)
	case "connector.search":
		var hits []reader.Hit
		hits, err = r.Search(ctx, p.Query, p.Limit, since, p.Keep)
		res = map[string]any{"hits": hits}
	}
	switch {
	case errors.Is(err, reader.ErrNoPermission):
		return nil, &ext.Error{Code: "no_permission", Message: string(r.Status(ctx).Error)}
	case errors.Is(err, reader.ErrNoChat):
		return nil, &ext.Error{Code: "no_chat", Message: "no such conversation"}
	case err != nil:
		return nil, err
	}
	return res, nil
}
