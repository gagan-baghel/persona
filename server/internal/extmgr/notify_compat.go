package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func (ps *extensions) notifyCompat(ctx context.Context, run *extension.Extension, token string, params json.RawMessage) (any, error) {
	var request extwire.NotifyRequest
	decoder := json.NewDecoder(bytes.NewReader(params))
	decoder.DisallowUnknownFields()
	if len(params) > 16<<10 || decoder.Decode(&request) != nil || request.OccurrenceKey == "" || request.Destination == nil ||
		request.Category != "" || request.ID != "" || request.Silent || request.Level != "" || len(request.Actions) != 0 || request.Validate() != nil {
		return nil, &rpc.Error{Code: bus.CodeInvalidParams, Message: "invalid notification occurrence"}
	}
	hello := ps.h.hello.Load()
	if hello == nil || hello.NotifyOccurrences || ps.h.opts.Hub == nil {
		return nil, errors.New("legacy notification transport unavailable")
	}
	grant := ps.h.authorize(extwire.Authorize{Hash: hashToken(token), Pattern: "POST /api/v1/notify", Method: "POST", Path: "/api/v1/notify"})
	live := ps.reg.SnapshotExact(run.Record.ID)
	if !grant.OK || grant.NotifyInstallation == "" || grant.Extension != run.Record.ID || !sameExtensionRevision(live, run) ||
		!live.Record.Enabled || live.Problem != "" || !slices.Contains(live.Record.Granted.Hub, extension.ScopeNotify) {
		return nil, &rpc.Error{Code: extension.CodePermissionDenied, Message: "requires an installed extension with explicit notify permission"}
	}
	key := extwire.NotifyHandOverID(grant.NotifyInstallation, request.OccurrenceKey)
	result, err := buswire.Call(ctx, ps.h.opts.Hub, assistantwire.NotifyMethod, assistantwire.NotifyRequest{Notification: assistantwire.Notification{
		Kind: assistantwire.NotifyPush, ID: key, RelatedKey: key, Subtitle: grant.Name,
		Title: request.Title, Body: request.Body, Level: request.PushLevel, Link: request.Link,
	}})
	if err == nil && !result.OK {
		err = errors.New("notification not acknowledged")
	}
	return struct{}{}, err
}
