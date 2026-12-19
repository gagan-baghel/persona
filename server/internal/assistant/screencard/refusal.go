package screencard

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/screen"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Refusal preserves a node's refusal and identifies the terminal that kept the message out.
func Refusal(ctx context.Context, host platform.Base, c proto.Session, err error) error {
	var re *rpc.Error
	if c.SessionID == "" || !errors.As(err, &re) || re.Code != screen.DialogOpen {
		return err
	}
	data := map[string]any{}
	if len(re.Data) > 0 && json.Unmarshal(re.Data, &data) != nil {
		return err
	}
	if data == nil {
		data = map[string]any{}
	}
	if id, _ := data["session_id"].(string); id != "" && id != c.SessionID {
		return err
	}
	if id, _ := data["machine_id"].(string); id != "" && id != c.MachineID {
		return err
	}
	data["machine_id"], data["session_id"] = c.MachineID, c.SessionID
	head, _ := data["dialog"].(string)
	if head == "" {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		var scr struct{ Text string }
		if host.Call(rctx, c.MachineID, "session.screen", map[string]any{"session_id": c.SessionID, "lines": 60}, &scr) == nil {
			head = screen.CodexDialogHead(scr.Text)
			if head == "" {
				head = screen.DialogHead(screen.Plain(scr.Text))
			}
		}
	}
	message := re.Message
	if head != "" {
		head = textfmt.Clip(head, 120)
		data["dialog"] = head
		if data["delivered"] == "none" || data["delivered"] == nil {
			data["delivered"] = "none"
			message = i18n.T(host.Lang(ctx), "rpc-errors.dialog_open_agent", i18n.Args{"agent": c.SessionID, "dialog": head})
		}
	}
	raw, marshalErr := json.Marshal(data)
	if marshalErr != nil {
		return err
	}
	return &rpc.Error{Code: re.Code, Message: message, Data: raw}
}
