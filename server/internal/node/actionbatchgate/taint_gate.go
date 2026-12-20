package actionbatchgate

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/actionbatch"
	"github.com/nwverse/persona/server/internal/execpolicy"
	"github.com/nwverse/persona/server/internal/proto"
)

// InspectableJSONObject reports whether data decodes cleanly to a JSON object.
func InspectableJSONObject(data []byte) bool {
	v, ok := actionbatch.DecodeJSON(data)
	if !ok {
		return false
	}
	_, isObj := v.(map[string]any)
	return isObj
}

// BuildTaintPivotCard configures ix as an explicit one-shot (no-Always) owner confirmation card for a
// high-risk pivot write attempted from a session tainted by external content.
func BuildTaintPivotCard(ix proto.Interaction, command string, dec execpolicy.TaintPivotDecision, taint *proto.ContentTaint) proto.Interaction {
	ix.Kind = proto.IxPermission
	ix.ToolName = cmp.Or(ix.ToolName, "Bash")
	ix.AlwaysKeys = nil
	ix.FamilyKeys = nil
	ix.WriteOperation = true
	ix.OutwardWrite = true
	src := "external content"
	if taint.Active() {
		src = string(taint.SourceClass)
		if taint.Origin != "" {
			src += " (" + taint.Origin + ")"
		}
	}
	ix.Summary = fmt.Sprintf("Tainted session (%s) requested %s pivot: %s", src, dec.Match().Class(), strings.TrimSpace(command))
	return ix
}

// TaintPivotDenyReason formats the refusal returned to the model when a tainted pivot write is denied.
func TaintPivotDenyReason(dec execpolicy.TaintPivotDecision, userMsg string) string {
	if msg := strings.TrimSpace(userMsg); msg != "" {
		return msg
	}
	return fmt.Sprintf("Blocked %s write in tainted session (%s): explicit owner approval required.", dec.Match().Class(), cmp.Or(dec.Match().Reason(), string(dec.Match().Class())))
}
