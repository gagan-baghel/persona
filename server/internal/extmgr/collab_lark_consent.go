package extmgr

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/botport"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/collabport"
	"github.com/nwverse/persona/server/internal/collabwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	collabLarkMaxRequests = 50
	collabLarkSeen        = 4096
)

var errCollabLarkDecision = i18n.Err("hub-collab.lark_decision")

type collabLarkRequestView struct {
	ChatName string   `json:"chat_name,omitempty"`
	ID       string   `json:"id"`
	ChatID   string   `json:"chat_id"`
	RootID   string   `json:"root_id"`
	Mode     string   `json:"mode"`
	Topic    string   `json:"topic"`
	Members  []string `json:"members"`
}

type collabLarkRequest struct {
	collabLarkRequestView
	Chair  collabwire.ParticipantID   `json:"chair"`
	Pair   string                     `json:"pair"`
	Roster string                     `json:"roster"`
	Order  []collabwire.ParticipantID `json:"order"`
}

type collabLarkSummaryPreview struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type collabLarkBindingView struct {
	ChatName       string                    `json:"chat_name,omitempty"`
	ID             string                    `json:"id"`
	ChatID         string                    `json:"chat_id"`
	RootID         string                    `json:"root_id"`
	Mode           string                    `json:"mode"`
	GroupID        collabwire.GroupID        `json:"group_id"`
	Summary        *collabLarkSummaryPreview `json:"summary,omitempty"`
	DeliveryFailed bool                      `json:"delivery_failed,omitempty"`
}

type collabLarkChange struct {
	Enabled         *bool               `json:"enabled"`
	EnableRequests  *bool               `json:"enable_requests"`
	TemplateGroupID *collabwire.GroupID `json:"template_group_id"`
	Approve         string              `json:"approve_request"`
	Reject          string              `json:"reject_request"`
	Revoke          string              `json:"revoke_binding"`
	Share           string              `json:"share_summary"`
	Discard         string              `json:"discard_summary"`
}

// valid delegates the neutral change-shape rule to collabport and applies the
// legacy enable_requests alias resolution back to this request.
func (in *collabLarkChange) valid() bool {
	enabled, ok := collabport.LarkChangeValid(in.Enabled, in.EnableRequests, in.TemplateGroupID != nil,
		in.Approve, in.Reject, in.Revoke, in.Share, in.Discard)
	if !ok {
		return false
	}
	in.Enabled = enabled
	return true
}

// An owner who unpairs and pairs again must approve anew, even with the same bot.
// The pure fingerprint rule takes neutral strings; the bot-settings shape stays here.
func collabLarkPair(set FeishuBotSettings) string {
	if set.Owner == nil {
		return ""
	}
	return collabport.LarkPair(set.Enabled, set.AppID, set.Domain, set.Owner.OpenID, set.Owner.At)
}

func (h *Manager) collabLarkClient(ctx context.Context, pair, chat string) botport.Client {
	if on, err := h.collabOn(ctx); err != nil || !on || pair == "" || chat == "" {
		return nil
	}
	api, set := h.botAPI()
	if api == nil || collabLarkPair(set) != pair || set.groupChatBlocked(chat) {
		return nil
	}
	return api
}

func newCollabLarkRequest(ctx context.Context, eng collabport.Engine, template collabwire.GroupID, topic string, names []string) (collabLarkRequest, error) {
	var req collabLarkRequest
	seats, err := collabport.LarkSeats(ctx, eng, template)
	if err != nil {
		return req, err
	}
	req.ID, req.Topic = feishuSendUUID(), topic
	chair, order, members, roster, err := collabport.BuildLarkRequestPlan(seats, names)
	if err != nil {
		return req, err
	}
	req.Chair, req.Order, req.Members, req.Roster = chair, order, members, roster
	return req, nil
}

func (h *Manager) collabLarkView(ctx context.Context, st collabLarkState) collabLarkView {
	v := collabLarkView{Enabled: st.Enabled, TemplateGroupID: st.TemplateGroupID, Topics: len(st.Bindings),
		Requests: []collabLarkRequestView{}, Bindings: []collabLarkBindingView{}}
	// Optional labels are local hints. The exact IDs always remain visible.
	labels := map[string]string{}
	h.bots.mu.Lock()
	if access := h.bots.set.GroupAccess; access != nil {
		for _, c := range access.AllowedChats {
			labels[c.ID] = c.Name
		}
	}
	for _, c := range h.bots.set.TopicChats {
		if c.Name != "" {
			labels[c.ChatID] = c.Name
		}
	}
	h.bots.mu.Unlock()
	for _, r := range st.Requests {
		r.ChatName = labels[r.ChatID]
		v.Requests = append(v.Requests, r.collabLarkRequestView)
	}
	for _, b := range st.Bindings {
		v.Bindings = append(v.Bindings, collabLarkBindingView{ID: b.ID, ChatName: labels[b.ChatID], ChatID: b.ChatID, RootID: b.RootID,
			Mode: b.Mode, GroupID: b.GroupID, DeliveryFailed: b.Outstanding > 0, Summary: h.collabLarkPreview(ctx, b)})
	}
	return v
}

func (h *Manager) disableCollabLark(ctx context.Context) error {
	l := &h.collabLark
	l.bindMu.Lock()
	defer l.bindMu.Unlock()
	st, err := h.collabLarkLoad(ctx)
	if err != nil || !st.Enabled {
		return err
	}
	bindings := st.Bindings
	st.Enabled = false
	st.Requests = nil
	st.Bindings = nil
	l.mu.Lock()
	err = h.collabLarkSaveLocked(ctx, st)
	l.mu.Unlock()
	if err != nil {
		return err
	}
	return h.collabLarkStopGranted(ctx, bindings)
}

// All decisions hold bindMu. Consume a decision before execution. A lost response
// can never schedule the same request or publish the same reviewed text twice.
func (h *Manager) collabLarkDecide(ctx context.Context, st collabLarkState, in collabLarkChange) error {
	if !st.Enabled {
		return errCollabLarkDecision
	}
	l := &h.collabLark
	for i, req := range st.Requests {
		if req.ID == "" || req.ID != in.Approve && req.ID != in.Reject {
			continue
		}
		l.mu.Lock()
		next := l.state
		next.Requests = slices.Delete(slices.Clone(next.Requests), i, i+1)
		err := h.collabLarkSaveLocked(ctx, next)
		l.mu.Unlock()
		if err != nil || in.Reject != "" {
			return err
		}
		return h.collabLarkApprove(ctx, st.TemplateGroupID, req)
	}
	for i, b := range st.Bindings {
		if in.Revoke != "" && b.ID == in.Revoke {
			l.mu.Lock()
			next := l.state
			next.Bindings = slices.Delete(slices.Clone(next.Bindings), i, i+1)
			err := h.collabLarkSaveLocked(ctx, next)
			l.mu.Unlock()
			if err != nil {
				return err
			}
			return h.collabLarkStopGranted(ctx, []collabLarkBinding{b})
		}
		preview := h.collabLarkPreview(ctx, b)
		if preview == nil || preview.ID != in.Share && preview.ID != in.Discard {
			continue
		}
		claim := func(current *collabLarkBinding) bool {
			if current.Candidate != b.Candidate {
				return false
			}
			current.Candidate = ""
			return true
		}
		if in.Share != "" {
			if !h.collabLarkCommitPost(b, "summary:"+preview.ID, preview.Text, claim) {
				return errCollabLarkDecision
			}
		} else if !h.collabLarkUpdate(ctx, b, claim) {
			return errCollabLarkDecision
		}
		return nil
	}
	return errCollabLarkDecision
}

func (h *Manager) collabLarkApprove(ctx context.Context, template collabwire.GroupID, req collabLarkRequest) error {
	if h.collabLarkClient(ctx, req.Pair, req.ChatID) == nil {
		return errCollabLarkDecision
	}
	eng, _, _, err := h.collabEngine(ctx)
	if err != nil {
		return err
	}
	seats, err := collabport.LarkSeats(ctx, eng, template)
	if err != nil || collabport.LarkRoster(collabport.LarkSelectedSeats(req.Chair, req.Order, seats)) != req.Roster {
		return errCollabLarkTemplate
	}
	group, made, err := h.collabLarkGroup(ctx, eng, template, req)
	if err != nil {
		return err
	}
	run, err := eng.StartRoundtable(ctx, collabwire.StartRoundtableRequest{GroupID: group, Topic: req.Topic, InitiatedByID: collabOwnerID,
		Policy: collabwire.RunPolicy{Mode: collabwire.RunPolicyModeRoundtable, ChairID: req.Chair, ParticipantOrder: req.Order}})
	if err != nil {
		return err
	}
	b := collabLarkBinding{ID: req.ID, ChatID: req.ChatID, RootID: req.RootID, Mode: req.Mode, Pair: req.Pair, GroupID: group, RunID: run.ID, CreatedAt: time.Now().UTC()}
	l := &h.collabLark
	l.mu.Lock()
	next := l.state
	var removed []collabLarkBinding
	list := slices.DeleteFunc(slices.Clone(next.Bindings), func(prev collabLarkBinding) bool {
		if !prev.matchesDestination(b.ChatID, b.RootID, b.Mode) {
			return false
		}
		removed = append(removed, prev)
		return true
	})
	next.Bindings = append(list, b)
	if len(next.Bindings) > collabLarkMaxBindings {
		removed = append(removed, next.Bindings[0])
		next.Bindings = next.Bindings[1:]
	}
	err = h.collabLarkSaveLocked(ctx, next)
	l.mu.Unlock()
	// A different roster may require a fresh private group. Stop displaced
	// grants after withdrawing their destinations and before dispatching.
	if err == nil {
		err = h.collabLarkStopGranted(ctx, removed)
	}
	if err == nil && h.collabLarkClient(ctx, b.Pair, b.ChatID) == nil {
		err = errCollabLarkDecision
	}
	if err == nil {
		_, err = eng.ConfirmRoundtableAgenda(ctx, group, run.ID, collabOwnerID, nil)
	}
	if err != nil {
		_, _, _ = eng.EndRun(context.WithoutCancel(ctx), group, run.ID, collabOwnerID, "")
		return err
	}
	_, set := h.botAPI()
	if collabLarkPair(set) == req.Pair {
		h.audit(context.Background(), channel.Feishu, auditBotCollabRoundtable, botChatActor(set.Owner.OpenID),
			map[string]any{"chat_id": b.ChatID, "group_id": string(group), "new_group": made, "members": len(req.Order), "mode": b.Mode})
	}
	return nil
}

func (b collabLarkBinding) owns(id collabwire.GroupRunID) bool {
	return collabport.LarkOwnsRun(b.RunID, b.FollowupID, id)
}

// Withdraw the destination first. EndRun checks the exact active ID again
// under the engine lock, protecting an unrelated run started in Messages.
func (h *Manager) collabLarkStopGranted(ctx context.Context, bindings []collabLarkBinding) error {
	if len(bindings) == 0 {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	eng, _, _, err := h.collabEngine(stopCtx)
	if err != nil {
		return err
	}
	var failed error
	for _, b := range bindings {
		g, err := eng.GetGroup(stopCtx, b.GroupID)
		if err != nil || !b.owns(g.ActiveRunID) {
			continue
		}
		if _, _, err := eng.EndRun(stopCtx, b.GroupID, g.ActiveRunID, collabOwnerID, ""); err != nil {
			failed = err
		}
	}
	return failed
}
