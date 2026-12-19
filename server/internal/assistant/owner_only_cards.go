package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Owner-only cards (#19438, #9063): extensions and scoped credentials may only decline/dismiss owner-only cards;
// other answers get 403 owner_only_card before claiming, and Always is stripped.
var errOwnerOnlyCard = i18n.Err("assistant-owner_only_cards.refused")

const ownerOnlyCardAudit = "owner_only_card_refused"

type ownerOnlyCard struct{ reason string }

func ownerOnlyFormOrSecret() ownerOnlyCard  { return ownerOnlyCard{reason: "form_or_secret"} }
func ownerOnlyOwnerAction() ownerOnlyCard   { return ownerOnlyCard{reason: "owner_action"} }
func ownerOnlyExtensionPage() ownerOnlyCard { return ownerOnlyCard{reason: "extension_page"} }
func ownerOnlyDecisionClass() ownerOnlyCard { return ownerOnlyCard{reason: "decision_class"} }
func ownerOnlyApproval() ownerOnlyCard      { return ownerOnlyCard{reason: "owner_approval"} }
func (c ownerOnlyCard) ownerOnly() bool     { return c.reason != "" }

func ownerOnlyCardOf(ix proto.Interaction) ownerOnlyCard {
	switch {
	case ix.ToolName == proto.SecretHandoffTool || proto.SecretRunEnvInteraction(ix) || ownerSettingsCardID(ix.ID):
		return ownerOnlyCard{}
	case secretOrForm(ix) || ix.Elicitation != nil:
		return ownerOnlyFormOrSecret()
	case ix.OwnerProposal || ix.ApprovalBatchID != "":
		return ownerOnlyOwnerAction()
	case ix.ToolName == extmgr.UIConfirmTool && ix.MachineID == "" && ix.Cwd == "":
		return ownerOnlyExtensionPage()
	}
	switch ix.DecisionClass {
	case proto.DecisionMoney, proto.DecisionIrreversible, proto.DecisionInPerson:
		return ownerOnlyDecisionClass()
	}
	if ix.Reversible != nil && !*ix.Reversible {
		return ownerOnlyDecisionClass()
	}
	switch {
	case (ix.Kind == proto.IxPermission || ix.Kind == proto.IxPlan) && userApproval(ix) != "",
		ix.Kind == proto.IxScreen && userScreen(ix) != "":
		return ownerOnlyApproval()
	}
	return ownerOnlyCard{}
}

func (s *Service) openForAnswer(id string) (proto.Interaction, bool) {
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	p := s.fleet.interactions[id]
	if p == nil || p.claimed || p.persisting != nil || !p.answerDelivery.IsOpen() {
		return proto.Interaction{}, false
	}
	return p.displayInteraction(), true
}

// answerOnlyDeclines reports whether r only says no: a dismiss, a question's cancel, a denied permission, a plan sent
// back, or a declined elicitation, with at most the words that go with a no (message, feedback). Anything that would
// act (an allow or approval, answers, field values, keys, an option, an edited text, a sender, an "Always") is not.
func answerOnlyDeclines(r proto.Resolution) bool {
	denied := r.Allow != nil && !*r.Allow
	sentBack := r.Approve != nil && !*r.Approve
	declined := r.Action == "decline" || r.Action == "cancel"
	if !(r.Dismiss || r.Cancel || denied || sentBack || declined) {
		return false
	}
	if r.Allow != nil && *r.Allow || r.Approve != nil && *r.Approve || r.Action != "" && !declined || r.Always ||
		len(r.Answers) > 0 || len(r.Content) > 0 || len(r.Keys) > 0 || len(r.PreKeys) > 0 || len(r.Options) > 0 ||
		r.Option != "" || r.Text != "" || r.EditedText != "" || r.SelectedSender != "" || r.Mode != "" && !sentBack {
		return false
	}
	for _, v := range r.Values {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}

// extensionAnswerRefused says whether an answer r not the owner's (notOwnerAnswer) may not settle card ix, and why:
// the card is owner-only and r does more than decline it. The zero ownerOnlyCard: it may.
func extensionAnswerRefused(ix proto.Interaction, r proto.Resolution) ownerOnlyCard {
	if answerOnlyDeclines(r) {
		return ownerOnlyCard{}
	}
	return ownerOnlyCardOf(ix)
}

// ownerOnlyReanswer is reanswerFor's refusal of an extension's changed answer to owner-only card ix.
type ownerOnlyReanswer struct {
	ix   proto.Interaction
	card ownerOnlyCard
}

func (e *ownerOnlyReanswer) Error() string { return errOwnerOnlyCard.Error() }

// refuseOwnerOnly answers a refused answer to card ix (403 owner_only_card, with the reason) and, for an extension's
// token, records it in that extension's audit log, from route (resolve, reanswer).
func (s *Service) refuseOwnerOnly(w http.ResponseWriter, r *http.Request, ix proto.Interaction, card ownerOnlyCard, route string) {
	s.auditOwnerOnly(r.Context(), r.Header.Get(ExtensionHeader), ix, card, route)
	body := apierr.CodeBody(w, http.StatusForbidden, proto.CodeOwnerOnlyCard, errOwnerOnlyCard)
	body["reason"] = card.reason
	apierr.WriteBody(w, http.StatusForbidden, body)
}

// ownerOnlyAuditDetail is what the audit keeps of a refusal: ids and the reason, never the answer.
type ownerOnlyAuditDetail struct {
	InteractionID string `json:"interaction_id"`
	MachineID     string `json:"machine_id,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	Reason        string `json:"reason"`
	Route         string `json:"route"`
}

func (s *Service) auditOwnerOnly(ctx context.Context, extension string, ix proto.Interaction, card ownerOnlyCard, route string) {
	extension = strings.TrimSpace(extension)
	w, ok := s.store().(extensionAuditWriter)
	if extension == "" { // a scoped device credential: no extension's audit to keep it in
		s.logf("scoped credential: answer to owner-only card %s refused (%s)", ix.ID, card.reason)
		return
	}
	if !ok {
		s.logf("extension %s: answer to owner-only card %s refused (%s); not recorded in its audit", extension, ix.ID, card.reason)
		return
	}
	raw, err := json.Marshal(ownerOnlyAuditDetail{InteractionID: ix.ID, MachineID: ix.MachineID, SessionID: ix.SessionID,
		Reason: card.reason, Route: route})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := w.AddExtensionAudit(ctx, extension, ownerOnlyCardAudit, "extension:"+extension, raw); err != nil {
		s.logf("extension %s: answer to owner-only card %s refused (%s); not recorded in its audit: %v", extension, ix.ID, card.reason, err)
	}
}
