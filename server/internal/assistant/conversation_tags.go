package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/convproject"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/kb"
)

type tagsHost struct {
	platform.Base
	s *Service
}

func (s *Service) tagEditor() convtags.Editor[storedSettings] {
	return convtags.NewEditor[storedSettings](tagsHost{s, s}, &s.prefs.change, &s.tags)
}

// Organize chats (convorganize, #32854) reads the assistant as GET /api/v1/assistant answers it, group membership
// included (#33538), leaves the registry's supervisors out and runs on Sorting's model.
func (h tagsHost) Snapshot(ctx context.Context) ([]byte, []string, error) {
	cfg, members, ok := h.s.settingsAndMembership(ctx)
	if !ok {
		return nil, nil, errors.New("read conversation groups and members")
	}
	v := h.s.viewWithSettings(ctx, h.s.effective(ctx, cfg), false)
	members.Apply(v.Conversations, v.Manager, h.s.sameMachine)
	raw, err := json.Marshal(v)
	return raw, h.s.supervisors(ctx).ActiveIDs(ctx), err
}
func (h tagsHost) Model(ctx context.Context) (*ai.Client, error) {
	_, err := h.s.models().ResolveModel(ctx, models.PurposeOrganize)
	return h.s.models().PurposeModel(models.PurposeOrganize), err
}
func (tagsHost) ValidConversationID(id string) bool { return validSessionID(id) }
func (tagsHost) GroupFields(record storedSettings) ([]assistantwire.ConversationGroup, []string) {
	v := record.Value()
	return v.ConversationGroups, v.ConversationTagFilters
}
func (tagsHost) WithGroupFields(record storedSettings, groups []assistantwire.ConversationGroup, filters []string) storedSettings {
	v := record.Value()
	v.ConversationGroups, v.ConversationTagFilters = groups, filters
	return record.With(v)
}

// stageConversationDefaultTagsLocked keeps a new channel conversation's defaults in the
// transaction that delivers its receipt. The profile write lock precedes the channel and tag books.
func (s *Service) stageConversationDefaultTagsLocked(ctx context.Context, st Store, run *channel.Run, tags []string, save func(map[string]int64, convtags.Records) (bool, error)) error {
	return s.tagEditor().CommitDefaultsLocked(ctx, st, run.MachineID, run.SessionID, tags, titleByAssistant, save)
}

func (h tagsHost) LegacyGroups(ctx context.Context) []assistantwire.ConversationGroup {
	return h.s.settings(ctx).ConversationGroups
}

// The accepted message and its saved first turn both supply defaults after recovery.
func (tagsHost) CompareGroupRename(ctx context.Context, st convtags.GroupStore, expected map[string]int64, values map[string]any, from, to string) (map[string]int64, bool, error) {
	return st.CompareSettingsWithPendingAdmissions(ctx, expected, values, func(payload, checkpoint []byte) ([]byte, []byte, error) {
		var err error
		payload, err = convtags.RenameStoredTags(payload, []string{"Message", "default_tags"}, from, to)
		if err != nil {
			return nil, nil, err
		}
		checkpoint, err = convtags.RenameStoredTags(checkpoint, []string{"turn", "start", "default_tags"}, from, to)
		return payload, checkpoint, err
	})
}

// Route from the same private profile the write guards, not an earlier cached route. Live targets guard the deletion
// ledger too, even when another manager is the first to insert it. Legacy tag-only edits have no revision store.
func (h tagsHost) TagTarget(ctx context.Context, st settings.RevisionStore, profile *storedSettings, machine, id string) (string, int64, error) {
	s := h.s
	if machine == "" {
		if profile == nil {
			machine = s.directionMachineNow(ctx, id)
		} else {
			machine = s.directionMachine(ctx, s.effective(ctx, profile.Value()), id)
		}
	}
	if machine == "" || !validSessionID(id) {
		return "", 0, errors.New("invalid conversation id")
	}
	if err := s.conversationAvailable(ctx, machine, id); err != nil || st == nil {
		return machine, 0, err
	}
	var rows map[string]deletedConversation
	rev, _, err := st.SettingWithRevision(ctx, deletedConversationsKey, &rows)
	if err != nil {
		return "", 0, err
	}
	for _, alias := range s.physicalAliases(machine) {
		if _, deleted := lookupRuntimeListID(rows, alias, id); deleted {
			return "", 0, s.conversationDeletedError(ctx)
		}
	}
	return machine, rev, nil
}

// Only the JSON profile and tags committed together. Refresh just the independent digest, from that same store.
// A read outage after commit expires the cache, but must not report that the durable mutation failed.
func (h tagsHost) InstallGroupProfile(ctx context.Context, st settings.RevisionStore, profile *storedSettings) {
	digest, err := settings.ReadDigest(ctx, st)
	h.s.prefs.profile.InstallGroup(profile, digest, err, func(p storedSettings) *int { return p.Value().attentionDigest }, withProfileDigest)
}

// Keep the last confirmed retention and other settings. Only a settled read may mark them fresh again.
func (h tagsHost) InvalidateGroupProfile(before int64) {
	h.s.prefs.profile.Invalidate(&before)
}

func (h tagsHost) GroupsChanged(ctx context.Context) {
	h.s.broadcastEvent(context.WithoutCancel(ctx), assistantwire.SettingsChangedEvent{
		Type: assistantwire.SettingsChangedEventType, Manager: assistantwire.ManagerID(h.s.managerIdentity()),
	})
	h.s.settingsChanged(ctx)
}

// Capture groups and membership together. Reading them never publishes a snapshot or retries a write.
func (s *Service) settingsAndMembership(ctx context.Context) (Settings, convtags.Membership, bool) {
	st, ok := s.store().(settings.RevisionStore)
	if !ok {
		v, ok := s.settingsLastGood(ctx)
		return v, convtags.Membership{}, ok && s.tags.LegacyViewOK()
	}
	b := &s.prefs
	b.change.Lock()
	defer b.change.Unlock()
	for retry := false; ; retry = true {
		cached, fresh, pending, publish := b.profile.PairedRead(retry)
		p, members, err := s.tags.View(ctx, st, cached, fresh, pending, func(p *storedSettings, d *int) (*storedSettings, bool) {
			*p = withProfileDigest(*p, d)
			return publish(p)
		})
		if err != nil {
			s.logf("read conversation groups and members: %v", err)
			return Settings{}, convtags.Membership{}, false
		}
		if p != nil {
			return p.Value(), members, true
		}
		if ctx.Err() != nil {
			return Settings{}, convtags.Membership{}, false
		}
	}
}

func (s *Service) conversationTagsRecords() (convtags.Records, bool) {
	return s.tags.Records(context.Background(), s)
}

func (s *Service) setConversationTags(ctx context.Context, machine, id string, tags []string, by string) (bool, error) {
	return s.tagEditor().ReplaceTags(ctx, machine, id, tags, by, nil)
}

// toolConversationTagsSet is the conversation_tags_set MCP tool. It reaches accessible conversations across spaces
// (with cross-space mutations confirmed via privacy.Decide), replaces the whole tag set after normalization, and
// records the change as the assistant's.
func (s *Service) toolConversationTagsSet(ctx context.Context, self string, args json.RawMessage) (out string, err error) {
	var a struct {
		ID      string          `json:"id"`
		Tags    []string        `json:"tags"`
		Project json.RawMessage `json:"project"` // its knowledge-base project (convproject, #31854)
	}
	if err := json.Unmarshal(args, &a); err != nil || a.Tags == nil && a.Project == nil {
		return "", fmt.Errorf("arguments: give tags, project or both (%v)", err)
	}
	c, err := s.accessibleConversation(ctx, self, strings.TrimSpace(a.ID))
	if err != nil {
		return "", err
	}
	if a.Project != nil {
		line, err := s.archived.projects.Tool(ctx, convProjectHost{s}, c.MachineID, c.SessionID, a.Project, func(p string) error {
			return s.confirmCrossSpaceMutation(ctx, self, c, "conversation_tags_set", p, "project of "+conversationName(c, s.settings(ctx).Main), args, "nothing changed")
		})
		if err != nil || a.Tags == nil {
			return line, err
		}
		defer func() { out += " " + line }()
	}
	name := conversationName(c, s.settings(ctx).Main)
	var kept []string
	oneGroup := ""
	changed, err := s.tagEditor().ReplaceTags(ctx, c.MachineID, c.SessionID, a.Tags, titleByAssistant, func(next []string, groups []assistantwire.ConversationGroup) error {
		kept = next
		// The card names the resolved conversation and shows only the exact tags that this write will save.
		proposal, err := json.Marshal(struct {
			ID   string   `json:"id"`
			Tags []string `json:"tags"`
		}{c.SessionID, next})
		if err != nil {
			return err
		}
		if list, err := convtags.NormalizeTags(a.Tags); err == nil && len(list) > len(next) {
			oneGroup = " A conversation is in one group at a time, so it keeps only the group it moves to: " + convtags.GroupOf(next, groups) + "."
		}
		return s.confirmCrossSpaceMutation(ctx, self, c, "conversation_tags_set", strings.Join(next, ", "), "tag "+name, proposal, "nothing changed")
	})
	if err != nil {
		return "", err
	}
	return convtags.SetReply(name, c.SessionID, kept, changed, c.SessionID == self, oneGroup), nil
}

type convProjectHost struct{ s *Service } // convproject's Host

func (h convProjectHost) Store() convproject.Store                     { return h.s.store() }
func (h convProjectHost) Engine(c context.Context) (*kb.Engine, error) { return h.s.knowledge.Get(c) }
func (h convProjectHost) Conversation(ctx context.Context, id string) (string, []string, error) {
	titles, _ := h.s.conversationTitles()
	tags, _ := h.s.conversationTagsRecords()
	words := []string{titles[id].title}
	if tags[id] != nil {
		words = append(words, tags[id].Tags...)
	}
	machine := h.s.directionMachineNow(ctx, id)
	return machine, words, h.s.conversationAvailable(ctx, machine, id)
}

// A space default applies only after an explicit or conversation project.
// A stale default must not prevent an otherwise valid task from being created.
func (s *Service) inheritedProject(ctx context.Context, id, given string) string {
	h := convProjectHost{s}
	if v := s.archived.projects.Inherited(ctx, h, id, given); v != "" {
		return v
	}
	slug, known := s.conversationSpace(ctx, id)
	if known && slug != "" {
		for _, project := range s.spaceProfile(ctx, slug).Projects {
			if v, err := convproject.Resolve(ctx, h, project); err == nil {
				return v
			}
		}
	}
	return ""
}
