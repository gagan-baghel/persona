// Package convorganize proposes groups for the recent Persona chats (Organize chats, #32854). It picks the chats the
// sidebar's Recent shows that are in no group and were active in the chosen window, sends only their titles to
// Sorting's model, and answers the groups the model proposes. It writes nothing: a client saves a proposal, edited
// or not, with convtags' apply route, which also takes Undo.
//
//persona:layer application
package convorganize

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Host is what Organize chats takes from the assistant.
type Host interface {
	platform.Base
	// Snapshot is the assistant as GET /api/v1/assistant answers it, as JSON (the same picture of Recent the apps draw),
	// and the chats the supervisor registry holds as supervisors (directions and spaces), which Recent leaves out.
	Snapshot(ctx context.Context) ([]byte, []string, error)
	// Model is the model Organize chats runs on (models.PurposeOrganize, Sorting's); an error when none can run it.
	Model(ctx context.Context) (*ai.Client, error)
}

const (
	// minChats is the fewest chats worth organizing; fewer answer an empty proposal without asking the model.
	minChats = 3
	// maxChats bounds what one request sends: the newest ones of a busy day.
	maxChats = 60
	// maxNewGroups is the most new groups one proposal makes.
	maxNewGroups = 6
	// answerTokens and timeout bound the model's answer.
	answerTokens = 1500
	timeout      = 45 * time.Second
	bodyMax      = 1 << 10
)

var (
	errUnavailable = i18n.Err("http-status.unavailable")
	errNoModel     = i18n.Err("assistant-conversation_tags.organize_no_model")
	errFailed      = i18n.Err("assistant-conversation_tags.organize_failed")
)

// Routes registers RouteConversationOrganize.
func Routes(handle func(string, http.HandlerFunc), h Host) {
	handle(assistantwire.RouteConversationOrganize, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		var in assistantwire.ConversationOrganizeRequest
		if err := reqbody.Decode(w, r, &in, bodyMax); err != nil || in.Hours == assistantwire.ConversationOrganizeWindowUnknown {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
			return
		}
		out, err := Propose(r.Context(), h, in.Hours, time.Now())
		switch {
		case errors.Is(err, errNoModel):
			apierr.WriteCode(w, http.StatusServiceUnavailable, "organize_no_model", err)
		case errors.Is(err, errFailed):
			apierr.WriteCode(w, http.StatusBadGateway, "organize_failed", err)
		case err != nil:
			apierr.Write(w, http.StatusServiceUnavailable, err)
		default:
			apierr.WriteJSON(w, out)
		}
	})
}

// view is the part of the assistant snapshot Organize chats reads (assistantwire's JSON names).
type view struct {
	Main       string `json:"main"`
	Background string `json:"background_supervisor"`
	Pinned     []struct {
		ID string `json:"conversation_id"`
	} `json:"pinned_conversations"`
	Groups        []assistantwire.ConversationGroup `json:"conversation_groups"`
	Filters       []string                          `json:"conversation_tag_filters"`
	Conversations []chat                            `json:"conversations"`
}

type chat struct {
	ID       string    `json:"session_id"`
	Title    string    `json:"title"`
	Archived bool      `json:"archived"`
	Deleted  bool      `json:"deleted"`
	Origin   string    `json:"origin"`
	Space    string    `json:"space"`
	Tags     []string  `json:"tags"`
	Updated  time.Time `json:"updated_at"`
}

// Propose answers the groups Sorting's model proposes for the chats Recent shows in no group and active in the last
// window before now. Fewer than minChats such chats is an empty proposal, without a model call.
func Propose(ctx context.Context, h Host, window assistantwire.ConversationOrganizeWindow, now time.Time) (assistantwire.ConversationOrganizeProposal, error) {
	out := assistantwire.ConversationOrganizeProposal{Hours: window, Groups: []assistantwire.ConversationOrganizeGroup{}}
	raw, supervisors, err := h.Snapshot(ctx)
	if err != nil { // the groups and their members unread: no proposal from a stale picture, as GET answers 503 then
		h.Logf("organize chats: read the assistant: %v", err)
		return out, errUnavailable
	}
	var v view
	if err := json.Unmarshal(raw, &v); err != nil {
		return out, err
	}
	groups := convtags.Groups(v.Groups, v.Filters)
	chats := candidates(v, supervisors, groups, now.Add(-window.Duration()))
	out.Considered = len(chats)
	if len(chats) < minChats {
		return out, nil
	}
	model, err := h.Model(ctx)
	if err != nil {
		h.Logf("organize chats: no model: %v", err)
		return out, errNoModel
	}
	l := h.Lang(ctx)
	system := prompts.RenderOrganizeChats(prompts.OrganizeChats{Language: string(l), LanguageName: l.Name(), MaxGroups: maxNewGroups, NameMax: convtags.TagMaxRunes})
	var answer struct {
		Groups []struct {
			Name  string `json:"name"`
			Chats []int  `json:"chats"`
		} `json:"groups"`
	}
	mctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := model.JSONMaxNoThinking(mctx, system, userMessage(chats, groups), answerTokens, &answer); err != nil {
		h.Logf("organize chats: model: %v", err)
		return out, errFailed
	}
	taken := make(map[int]bool, len(chats))
	var proposed []assistantwire.ConversationGroup // the new groups, colored after the existing ones
	for _, g := range answer.Groups {
		name := clip(g.Name)
		var picked []int
		for _, n := range g.Chats {
			if n >= 1 && n <= len(chats) && !taken[n] && !slices.Contains(picked, n) {
				picked = append(picked, n)
			}
		}
		same := func(e assistantwire.ConversationGroup) bool { return strings.EqualFold(e.Tag, name) }
		existing := slices.IndexFunc(groups, same)
		// A new group needs two chats, room among maxNewGroups and a name of its own; an existing one takes a single chat.
		if name == "" || len(picked) == 0 || existing < 0 && (len(picked) < 2 || len(proposed) == maxNewGroups || slices.ContainsFunc(proposed, same)) {
			continue
		}
		ids := make([]wireids.ConversationID, len(picked))
		for i, n := range picked {
			taken[n] = true
			ids[i] = wireids.ConversationID(chats[n-1].ID)
		}
		if existing >= 0 {
			out.Groups = append(out.Groups, assistantwire.ConversationOrganizeGroup{Tag: groups[existing].Tag, Color: groups[existing].Color, Existing: true, Conversations: ids})
			continue
		}
		proposed = append(proposed, assistantwire.ConversationGroup{Tag: name})
		out.Groups = append(out.Groups, assistantwire.ConversationOrganizeGroup{Tag: name, Conversations: ids})
	}
	colored, err := convtags.NormalizeGroups(append(slices.Clone(groups), proposed...))
	if err != nil && len(proposed) > 0 {
		// Too many groups for the list: the colors still follow the free ones in order; saving says what is wrong.
		colored, _ = convtags.NormalizeGroups(proposed)
	}
	for i := range out.Groups {
		if !out.Groups[i].Existing {
			if j := slices.IndexFunc(colored, func(c assistantwire.ConversationGroup) bool { return c.Tag == out.Groups[i].Tag }); j >= 0 {
				out.Groups[i].Color = colored[j].Color
			}
		}
	}
	return out, nil
}

// candidates are the chats Recent shows that are in no group and were active since, newest first, at most maxChats:
// not the main chat, the background supervisor, a supervisor (a direction) or a pinned chat; not archived, deleted,
// in another space, a scheduled task's or a side chat; and with a title to group by.
func candidates(v view, supervisors []string, groups []assistantwire.ConversationGroup, since time.Time) []chat {
	skip := map[string]bool{v.Main: true, v.Background: true}
	for _, id := range supervisors {
		skip[id] = true
	}
	for _, p := range v.Pinned {
		skip[p.ID] = true
	}
	var out []chat
	for _, c := range v.Conversations {
		c.Title = strings.Join(strings.Fields(c.Title), " ")
		if c.ID == "" || skip[c.ID] || c.Archived || c.Deleted || c.Space != "" || c.Origin == "task" || c.Origin == "aside" || c.Origin == "settings_assist" ||
			c.Title == "" || c.Updated.Before(since) || convtags.GroupOf(c.Tags, groups) != "" {
			continue
		}
		skip[c.ID] = true
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b chat) int { return b.Updated.Compare(a.Updated) })
	return out[:min(len(out), maxChats)]
}

// userMessage lists the chats by number, newest first, and then the existing groups.
func userMessage(chats []chat, groups []assistantwire.ConversationGroup) string {
	var b strings.Builder
	b.WriteString("Chats:\n")
	for i, c := range chats {
		fmt.Fprintf(&b, "%d. %s\n", i+1, c.Title)
	}
	b.WriteString("\nExisting groups:\n")
	if len(groups) == 0 {
		b.WriteString("(none)\n")
	}
	for _, g := range groups {
		fmt.Fprintf(&b, "- %s\n", g.Tag)
	}
	return b.String()
}

// clip is a group name as a tag keeps it: one line, trimmed, at most convtags.TagMaxRunes runes.
func clip(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	for utf8.RuneCountInString(name) > convtags.TagMaxRunes {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return strings.TrimSpace(name)
}
