package assistant

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/channelroute"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// ---- the channels as the hub has them ----

// channelsNow is the hub's list of the channels (channels.list), kept a few seconds: for what looks often (a run's
// sink every second, every card and turn's end).
func (s *Service) channelsNow(ctx context.Context) ([]channel.View, error) {
	c := &s.chans
	c.mu.Lock()
	if c.list != nil && time.Since(c.listAt) < 3*time.Second {
		out := c.list
		c.mu.Unlock()
		return out, nil
	}
	c.mu.Unlock()
	list, err := s.channelsFresh(ctx)
	return list.Channels, err
}

type channelTransportList struct {
	Channels        []channel.View                     `json:"channels"`
	TargetOverrides map[string]*channel.TargetOverride `json:"target_overrides"`
}

// channelsFresh is the hub's list of the channels now (the app's pages: a switch just changed shows at once).
func (s *Service) channelsFresh(ctx context.Context) (channelTransportList, error) {
	c := &s.chans
	started := time.Now()
	var res channelTransportList
	if err := s.appCall(ctx, AppChannels, ChannelsList, map[string]any{}, &res); err != nil {
		return channelTransportList{}, err
	}
	c.mu.Lock()
	if !c.listAt.After(started) {
		c.list, c.listAt = res.Channels, time.Now()
	}
	c.mu.Unlock()
	return res, nil
}

// forgetChannelList: a switch or binding changed: the next look asks the hub again.
func (s *Service) forgetChannelList() {
	s.chans.mu.Lock()
	s.chans.list, s.chans.listAt = nil, time.Now()
	s.chans.mu.Unlock()
}

// pluginChannel is channel id when a plugin contributes it (false when there is no such channel now, or the hub
// could not be asked).
func (s *Service) pluginChannel(ctx context.Context, id string) (channel.View, bool) {
	v, ok, _ := s.pluginChannelNow(ctx, id)
	return v, ok
}

// pluginChannelNow is pluginChannel telling the hub not answering (an error) from no such channel (false).
func (s *Service) pluginChannelNow(ctx context.Context, id string) (channel.View, bool, error) {
	list, err := s.channelsNow(ctx)
	if err != nil {
		return channel.View{}, false, err
	}
	for _, v := range list {
		if v.ID == id && v.Source == channel.SourcePlugin && (v.Kind == channel.KindIM || v.Kind == channel.KindMention) {
			return v, true, nil
		}
	}
	return channel.View{}, false, nil
}

// botLang is the language of what the bots and the channels write: the request's when the context carries one (the
// app's request, withRequestLang), else the user's (docs/protocol/i18n.md "Protocol"), zh-Hans while no client has said one.
func (s *Service) botLang(ctx context.Context) i18n.Lang {
	if l := i18n.From(ctx); l != "" {
		return l
	}
	return i18n.Lang(s.hello(ctx).Locale).Or(i18n.Default)
}

// withRequestLang is r with its Accept-Language (the hub relays the app's headers) in its context, for botLang.
func withRequestLang(r *http.Request) *http.Request {
	if l := i18n.FromRequest(r); l != "" {
		return r.WithContext(i18n.With(r.Context(), l))
	}
	return r
}

// channelList is every channel as the app sees it: the hub's list with what is the assistant's filled in.
func (s *Service) channelList(ctx context.Context) ([]channel.View, error) {
	s.chans.routingMu.Lock()
	defer s.chans.routingMu.Unlock()
	list, err := s.channelsFresh(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]channel.View, len(list.Channels))
	for i, v := range list.Channels {
		out[i], _, err = s.channelViewWithRevision(ctx, v)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) channelPrefsSnapshot(ctx context.Context, id string) (channelPrefs, bool) {
	c := &s.chans
	c.mu.Lock()
	defer c.mu.Unlock()
	s.loadChannelsLocked(ctx)
	return c.prefsForUpdate(id), c.loaded
}

func (s *Service) channelViewWithRevision(ctx context.Context, v channel.View) (channel.View, channelPrefs, error) {
	prefs, loaded := s.channelPrefsSnapshot(ctx, v.ID)
	if !loaded && !channelReadOnly(v) {
		return channel.View{}, channelPrefs{}, errChannelsUnread
	}
	v = s.channelWithPrefs(ctx, v, prefs)
	v.Revision = channelroute.Revision(v, prefs.RoutingVersion, prefs.Target, prefs.ThreadMode, prefs.ThreadIdleHours, prefs.Features)
	return v, prefs, nil
}

// filledChannel is v with its target, and a plugin channel's features.
func (s *Service) filledChannel(ctx context.Context, v channel.View) channel.View {
	prefs, _ := s.channelPrefsSnapshot(ctx, v.ID)
	return s.channelWithPrefs(ctx, v, prefs)
}

func (s *Service) channelWithPrefs(ctx context.Context, v channel.View, prefs channelPrefs) channel.View {
	switch {
	case v.ID == channel.Feishu:
		t := s.feishuChannelTarget(ctx)
		v.Target = &t
	case v.Source == channel.SourcePlugin && (v.Kind == channel.KindIM || v.Kind == channel.KindMention) && v.Installed:
		t := channel.Target{Kind: channel.TargetMain}
		if v.Kind == channel.KindMention {
			t.Kind = channel.TargetNew
		}
		if prefs.Target != nil {
			t = *prefs.Target
		}
		if t.Kind == channel.TargetConversation && t.Title == "" {
			t.Title = s.conversationTitle(ctx, t.MachineID, t.SessionID)
		}
		v.Target = &t
		v.ThreadMode = prefs.ThreadMode.ForDisplay(v.Capabilities.Threads)
		v.ThreadIdleHours = prefs.ThreadIdleHours
		if v.Kind == channel.KindIM {
			features := prefs.Features
			if features == nil {
				features = channel.DefaultFeatures
			}
			v.Features = channel.PluginFeatures(s.botLang(ctx), v.Capabilities, features)
		}
	}
	return v
}

// conversationTitle is how a conversation is called in the channel's settings.
func (s *Service) conversationTitle(ctx context.Context, machine, session string) string {
	c, ok := s.session(ctx, machine, session)
	if !ok {
		return ""
	}
	return conversationName(c, s.settings(ctx).Main)
}

type channelRead struct {
	view      channel.View
	prefs     channelPrefs
	overrides map[string]*channel.TargetOverride
}

func (s *Service) channelView(ctx context.Context, id string) (channelRead, bool, error) {
	s.chans.routingMu.Lock()
	defer s.chans.routingMu.Unlock()
	return s.channelViewLocked(ctx, id)
}

// channelViewLocked reads the settings and override hints while routingMu is held.
func (s *Service) channelViewLocked(ctx context.Context, id string) (channelRead, bool, error) {
	list, err := s.channelsFresh(ctx)
	if err != nil {
		return channelRead{}, false, err
	}
	for _, v := range list.Channels {
		if v.ID == id {
			view, prefs, err := s.channelViewWithRevision(ctx, v)
			return channelRead{view: view, prefs: prefs, overrides: list.TargetOverrides}, true, err
		}
	}
	return channelRead{}, false, nil
}

func (s *Service) channelDetail(ctx context.Context, id string) (channel.Detail, bool, error) {
	read, ok, err := s.channelView(ctx, id)
	if err != nil || !ok {
		return channel.Detail{}, ok, err
	}
	return s.channelDetailFrom(ctx, read), true, nil
}

func channelSettingsURL(v channel.View) string {
	switch {
	case v.ID == channel.Feishu:
		return "settings/connectors/feishu-bot"
	case v.ID != channel.App && v.Source == channel.SourcePlugin && v.Plugin != "":
		return "settings/plugins/" + v.Plugin
	default:
		return ""
	}
}

func (s *Service) channelDetailFrom(ctx context.Context, read channelRead) channel.Detail {
	v := read.view
	d := channel.Detail{
		View:           v,
		Conversations:  slices.Clone(read.prefs.Recent),
		TargetOverride: read.targetOverride(),
		SettingsURL:    channelSettingsURL(v),
	}
	switch v.ID {
	case channel.Feishu:
		d.Waiting = s.channelWaiting(v.ID)
		d.Waiting.Asks = s.larkModule().CardsWaiting()
	case channel.App:
	default:
		d.Waiting = s.channelWaiting(v.ID)
	}
	for i := range d.Conversations {
		if t := s.conversationTitle(ctx, d.Conversations[i].MachineID, d.Conversations[i].SessionID); t != "" {
			d.Conversations[i].Title = t
		}
	}
	return d
}

func (r channelRead) targetOverride() *channel.TargetOverride {
	v := r.view
	if channelReadOnly(v) || v.Target == nil {
		return nil
	}
	plugin := v.Source == channel.SourcePlugin && v.Installed
	if mode := r.prefs.ThreadMode; plugin && mode != "" {
		switch mode {
		case channel.ThreadModePerGroupAndTopic:
			return &channel.TargetOverride{Mode: channel.TargetOverrideGroupsAndTopics}
		case channel.ThreadModePerTopic:
			return &channel.TargetOverride{Mode: channel.TargetOverrideTopics}
		case channel.ThreadModePerChatAndTopic:
			return &channel.TargetOverride{Mode: channel.TargetOverrideChatsAndTopics}
		default:
			return nil
		}
	}
	if hint := r.overrides[v.ID]; hint != nil {
		return hint
	}
	// A missing map is an older manager. A map without an entry explicitly clears the transport hint.
	if r.overrides == nil && plugin && v.Capabilities.Threads {
		return &channel.TargetOverride{Mode: channel.TargetOverrideThreads}
	}
	return nil
}

// isAssistantConversation: session on machine is one of the assistant's conversations, as the hub lists it.
func (s *Service) isAssistantConversation(ctx context.Context, machine, session string) bool {
	list, err := s.sessions(ctx, machine)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(list, func(c proto.Session) bool { return c.SessionID == session && c.Assistant })
}
