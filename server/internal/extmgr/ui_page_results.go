package extmgr

import (
	"encoding/json"
	"net/url"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/uistream"
)

func (h *Manager) decodeUIActionResult(origin *extension.Manifest, params extension.UIParams, raw json.RawMessage) (extension.ActionResult, json.RawMessage, error) {
	var result struct {
		wire.ActionResult
		Conversation json.RawMessage `json:"conversation"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return extension.ActionResult{}, nil, err
	}
	if result.ProtectedCopy != nil {
		return extension.ActionResult{}, nil, pageError("invalid")
	}
	if result.Conversation != nil {
		installed := h.extensions.reg.SnapshotExact(origin.ID)
		if installed == nil || installed.Manifest != origin {
			return extension.ActionResult{}, nil, errWorkspaceUnavailable
		}
		intent, err := installed.ParseConversationAction(wire.WorkspaceUIID(params.Contribution), raw)
		if err != nil {
			return extension.ActionResult{}, nil, err
		}
		if len(params.ConversationPresentations) == 0 {
			var fields map[string]json.RawMessage
			_ = json.Unmarshal(raw, &fields)
			delete(fields, "conversation")
			raw, err = json.Marshal(fields)
			return result.ActionResult, raw, err
		}
		result.ActionResult.Conversation = &intent
	}
	return result.ActionResult, raw, nil
}

// pageResult checks the presentation-only schema and the existing native gates.
// Keep original bytes: optional false/empty properties are not DTO serialization.
func (h *Manager) pageResult(s *pageSession, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	} // older process bridges had no presentation result
	if err := uistream.ValidateActionResult(raw); err != nil {
		return nil, err
	}
	result, raw, err := h.decodeUIActionResult(s.manifest, s.params, raw)
	if err != nil {
		return nil, err
	}
	if err := checkPushes(s.manifest, s.item, nil, result.Push); err != nil {
		return nil, err
	}
	if result.Push != nil && result.Push.Presentation != "" && s.params.UIVersion < 18 {
		var fields, push map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields)
		_ = json.Unmarshal(fields["push"], &push)
		delete(push, "presentation")
		fields["push"], _ = json.Marshal(push)
		raw, _ = json.Marshal(fields)
	}
	if result.OpenURL != "" {
		target, err := url.Parse(result.OpenURL)
		if err != nil || target.User != nil {
			return nil, pageError("invalid")
		}
		if err := checkOpenURL(s.extension, s.manifest, s.item, "", result.OpenURL); err != nil {
			return nil, err
		}
	}
	if err := wire.CheckLines(result.Lines); err != nil {
		return nil, err
	}
	return append(json.RawMessage(nil), raw...), nil
}

func pageReceiptFrame(request string, receipt *wire.UIStreamReceipt, result json.RawMessage) json.RawMessage {
	frame := streamFrame("receipt", request, receipt)
	if len(result) == 0 {
		return frame
	}
	var envelope map[string]json.RawMessage
	_ = json.Unmarshal(frame, &envelope)
	var object map[string]json.RawMessage
	_ = json.Unmarshal(envelope["receipt"], &object)
	object["result"] = result
	envelope["receipt"], _ = json.Marshal(object)
	frame, _ = json.Marshal(envelope)
	return frame
}

func pageReplayFrame(frame json.RawMessage, request string) json.RawMessage {
	var reply struct {
		Receipt struct {
			wire.UIStreamReceipt
			Result json.RawMessage `json:"result"`
		} `json:"receipt"`
	}
	_ = json.Unmarshal(frame, &reply)
	return pageReceiptFrame(request, &reply.Receipt.UIStreamReceipt, replayPresentation(reply.Receipt.Result))
}

func replayPresentation(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	original := len(fields)
	delete(fields, "conversation")
	delete(fields, "push")
	if string(fields["open_url"]) != `""` {
		delete(fields, "open_url")
	}
	if string(fields["pop"]) == "true" {
		delete(fields, "pop")
	}
	if len(fields) == original {
		return raw
	}
	if len(fields) == 0 {
		return nil
	}
	result, _ := json.Marshal(fields)
	return result
}
