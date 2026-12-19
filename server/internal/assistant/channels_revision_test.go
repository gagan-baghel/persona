//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/channel"
)

func TestChannelRoutingRevisionRoundTrip(t *testing.T) {
	s, _, _ := threadsChannelService(t, true)
	const path = "/api/v1/channels/examplechat"
	revision := func(recBody []byte) string {
		t.Helper()
		var body struct {
			Revision string `json:"revision"`
		}
		if err := json.Unmarshal(recBody, &body); err != nil || body.Revision == "" {
			t.Fatalf("expected a channel revision: body=%s, decode error=%v", recBody, err)
		}
		return body.Revision
	}
	before := channelAPIRequest(t, s, http.MethodGet, path, "full", "")
	if before.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", before.Code, before.Body.String())
	}
	base := revision(before.Body.Bytes())
	saved := channelAPIRequest(t, s, http.MethodPut, path, "full",
		fmt.Sprintf(`{"expected_revision":%q,"thread_idle_hours":12}`, base))
	if saved.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", saved.Code, saved.Body.String())
	}
	if next := revision(saved.Body.Bytes()); next == base {
		t.Fatalf("the revision did not change after saving thread_idle_hours: %q", next)
	}
	stale := channelAPIRequest(t, s, http.MethodPut, path, "full",
		fmt.Sprintf(`{"expected_revision":%q,"thread_idle_hours":24}`, base))
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale PUT = %d %s, want 409", stale.Code, stale.Body.String())
	}
	assertChannelUpdateStatus(t, stale, http.StatusConflict, "settings_moved")
}

func TestChannelRevisionStableAcrossLocaleAndStorageOrder(t *testing.T) {
	f := newFakeHub().withMachine()
	f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		return map[string]any{"channels": []channel.View{{
			ID: "examplechat", Kind: channel.KindIM, Source: channel.SourcePlugin, Installed: true,
			Enabled: true, Capabilities: channel.Capabilities{Asks: channel.AsksText, Push: true, Threads: true},
		}}}, nil
	})
	get := func(s *Service, path, lang string, out any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Language", lang)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if err := json.Unmarshal(rec.Body.Bytes(), out); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("GET %s (%s) = %d %s, decode error=%v", path, lang, rec.Code, rec.Body, err)
		}
	}
	st := &memStore{}
	st.SetRaw(channelsKey, []byte(`{"examplechat":{"target":{"kind":"main","title":"Old title"},"features":{"asks":false,"pushes":true}}}`))
	s := newServiceOn(t, f, st)
	var english channel.Detail
	get(s, "/api/v1/channels/examplechat", "en", &english)
	if english.Revision == "" || english.ThreadMode != channel.ThreadModePerTopic || len(english.Features) == 0 {
		t.Fatalf("English detail = %+v", english)
	}

	// Reload the same saved routing with the features in a different order and different display data.
	st.SetRaw(channelsKey, []byte(`{"examplechat":{"features":{"pushes":true,"asks":false},"target":{"title":"New title","kind":"main"},"recent":[{"machine_id":"machine","session_id":"conversation"}]}}`))
	reloaded := newServiceOn(t, f, st)
	var japanese channel.Detail
	get(reloaded, "/api/v1/channels/examplechat", "ja", &japanese)
	var list struct {
		Channels []channel.View `json:"channels"`
	}
	get(reloaded, "/api/v1/channels", "zh-Hans", &list)
	if japanese.Revision != english.Revision || len(list.Channels) != 1 || list.Channels[0].Revision != english.Revision {
		t.Fatalf("revision differed across list/detail, language or reload: en=%q ja=%q list=%+v", english.Revision, japanese.Revision, list.Channels)
	}
	if japanese.ThreadMode != channel.ThreadModePerTopic || len(japanese.Features) == 0 ||
		japanese.Features[0].Title == english.Features[0].Title || len(japanese.Conversations) != 1 {
		t.Fatalf("reload changed the routing suggestion or missed localized labels or recent conversations: %+v", japanese)
	}
}

func TestChannelExpectedRevisionValidationAndLegacySave(t *testing.T) {
	s, f, _ := threadsChannelService(t, true)
	f.answerApp(AppChannels, ChannelsEnable, func(json.RawMessage) (any, error) {
		t.Error("a rejected revision reached the transport switch")
		return nil, nil
	})
	st := s.store().(*memStore)
	const path = "/api/v1/channels/examplechat"
	before := getChannelDetail(t, s, "examplechat")
	for _, tc := range []struct {
		input  string
		status int
		code   string
	}{
		{`"stale"`, http.StatusConflict, "settings_moved"},
		{`""`, http.StatusConflict, "settings_moved"},
		{`null`, http.StatusConflict, "settings_moved"},
		{`17`, http.StatusBadRequest, "bad_request"},
		{`true`, http.StatusBadRequest, "bad_request"},
		{`[]`, http.StatusBadRequest, "bad_request"},
		{`{}`, http.StatusBadRequest, "bad_request"},
	} {
		rec := channelAPIRequest(t, s, http.MethodPut, path, "full",
			fmt.Sprintf(`{"expected_revision":%s,"enabled":true,"thread_idle_hours":12}`, tc.input))
		assertChannelUpdateStatus(t, rec, tc.status, tc.code)
	}
	if _, exists := st.Raw(channelsKey); exists {
		t.Fatal("a rejected revision wrote preferences")
	}
	if after := getChannelDetail(t, s, "examplechat"); after.Revision != before.Revision {
		t.Fatalf("a rejected revision changed the current revision: %q -> %q", before.Revision, after.Revision)
	}
	rec := channelAPIRequest(t, s, http.MethodPut, path, "full", `{"thread_idle_hours":12}`)
	saved := channelUpdateDetail(t, rec)
	if saved.ThreadIdleHours != 12 || saved.Revision == before.Revision {
		t.Fatalf("legacy PUT did not commit its change: %+v", saved)
	}
}

func TestLegacyChannelPutChecksItsReadSnapshot(t *testing.T) {
	s, _, _ := threadsChannelService(t, true)
	const path = "/api/v1/channels/examplechat"
	legacy := httptest.NewRequest(http.MethodPut, path, &changeWhileReading{
		Reader: strings.NewReader(`{"thread_idle_hours":24}`),
		once: func() {
			// The legacy request has read the channel. Commit a different edit before it finishes decoding.
			channelUpdateDetail(t, channelAPIRequest(t, s, http.MethodPut, path, "full", `{"thread_idle_hours":12}`))
		},
	})
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, legacy)
	assertChannelUpdateStatus(t, rec, http.StatusConflict, "settings_moved")
	if after := getChannelDetail(t, s, "examplechat"); after.ThreadIdleHours != 12 {
		t.Fatalf("the legacy request overwrote the winning update: %+v", after)
	}
}

func TestConcurrentChannelPutsUseOneRevision(t *testing.T) {
	for _, tc := range []struct {
		name      string
		edits     [2]string
		transport bool
	}{
		{name: "different updates", edits: [2]string{`,"thread_idle_hours":12`, `,"thread_idle_hours":24`}},
		{name: "no-op updates"},
		{name: "transport and routing updates", transport: true,
			edits: [2]string{`,"enabled":true,"thread_idle_hours":12`, `,"enabled":true,"thread_idle_hours":24`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _ := threadsChannelService(t, true)
			switchCalls := 0
			if tc.transport {
				enabled := false
				f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
					return map[string]any{"channels": []channel.View{{
						ID: "examplechat", Kind: channel.KindIM, Source: channel.SourcePlugin, Installed: true, Enabled: enabled,
					}}}, nil
				})
				f.answerApp(AppChannels, ChannelsEnable, func(raw json.RawMessage) (any, error) {
					var in struct {
						On bool `json:"on"`
					}
					if err := json.Unmarshal(raw, &in); err != nil {
						return nil, err
					}
					enabled = in.On
					switchCalls++
					return nil, nil
				})
			}
			before := getChannelDetail(t, s, "examplechat")
			decoding := make(chan struct{}, len(tc.edits))
			commit := make(chan struct{})
			var responses [2]*httptest.ResponseRecorder
			var saves sync.WaitGroup
			for i, edit := range tc.edits {
				saves.Go(func() {
					body := fmt.Sprintf(`{"expected_revision":%q%s}`, before.Revision, edit)
					req := httptest.NewRequest(http.MethodPut, "/api/v1/channels/examplechat", &changeWhileReading{
						Reader: strings.NewReader(body),
						once: func() {
							decoding <- struct{}{}
							<-commit
						},
					})
					responses[i] = httptest.NewRecorder()
					s.ServeHTTP(responses[i], req)
				})
			}
			timer := time.NewTimer(5 * time.Second)
			defer timer.Stop()
			for range tc.edits {
				select {
				case <-decoding:
				case <-timer.C:
					close(commit)
					saves.Wait()
					t.Fatal("both PUTs did not reach the request body")
				}
			}
			close(commit)
			saves.Wait()

			var winner channel.Detail
			successes, conflicts := 0, 0
			for _, rec := range responses {
				if rec.Code == http.StatusOK {
					successes++
					winner = channelUpdateDetail(t, rec)
				} else {
					conflicts++
					assertChannelUpdateStatus(t, rec, http.StatusConflict, "settings_moved")
				}
			}
			if successes != 1 || conflicts != 1 || winner.Revision == before.Revision {
				t.Fatalf("successes=%d conflicts=%d, revision %q -> %q", successes, conflicts, before.Revision, winner.Revision)
			}
			if tc.transport && (!winner.Enabled || switchCalls != 1) {
				t.Fatalf("switch calls=%d, winning enabled=%t, want one call and enabled", switchCalls, winner.Enabled)
			}
			restarted := newServiceOn(t, f, s.store())
			if after := getChannelDetail(t, restarted, "examplechat"); after.Revision != winner.Revision || after.ThreadIdleHours != winner.ThreadIdleHours {
				t.Fatalf("the winning detail differs from saved state: winner=%+v after=%+v", winner, after)
			}
		})
	}
}

func TestChannelRevisionReloadsAfterLostCommitReply(t *testing.T) {
	_, f, _ := threadsChannelService(t, true)
	var loseReply sync.Once
	st := &memOver{memStore: &memStore{}}
	st.putSetting = func(ctx context.Context, key string, value any) error {
		err := st.memStore.PutSetting(ctx, key, value)
		if err == nil && key == channelsKey {
			loseReply.Do(func() { err = errors.New("lost commit reply") })
		}
		return err
	}
	s := newServiceOn(t, f, st)
	before := getChannelDetail(t, s, "examplechat")
	const path = "/api/v1/channels/examplechat"
	draft := fmt.Sprintf(`{"expected_revision":%q,"thread_idle_hours":12}`, before.Revision)
	assertChannelUpdateStatus(t, channelAPIRequest(t, s, http.MethodPut, path, "full", draft),
		http.StatusServiceUnavailable, "internal")
	assertChannelUpdateStatus(t, channelAPIRequest(t, s, http.MethodPut, path, "full", draft),
		http.StatusConflict, "settings_moved")
	if after := getChannelDetail(t, s, "examplechat"); after.Revision == before.Revision || after.ThreadIdleHours != 12 {
		t.Fatalf("the read missed the committed settings: before=%+v after=%+v", before, after)
	}
}

func TestFeishuChannelRevisionIncludesBotSettings(t *testing.T) {
	needsLarkLayer(t)
	f := newFakeHub().withMachine()
	enabled, cards := false, false
	f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		return map[string]any{
			"channels": []channel.View{{
				ID: channel.Feishu, Kind: channel.KindIM, Source: channel.SourceBuiltin, Installed: true,
				Enabled: enabled, Features: []channel.Feature{{ID: "cards", On: cards}},
			}},
			"target_overrides": map[string]*channel.TargetOverride{channel.Feishu: {Mode: channel.TargetOverrideTopics}},
		}, nil
	})
	configureCalls := 0
	f.answerApp(AppFeishu, FeishuConfigure, func(raw json.RawMessage) (any, error) {
		var in struct {
			Enabled  bool            `json:"enabled"`
			Features map[string]bool `json:"features"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		configureCalls++
		enabled, cards = in.Enabled, in.Features["cards"]
		return nil, nil
	})
	s := newTestService(t, f)
	before := getChannelDetail(t, s, channel.Feishu)
	saved := channelUpdateDetail(t, channelAPIRequest(t, s, http.MethodPut, "/api/v1/channels/feishu", "full",
		fmt.Sprintf(`{"expected_revision":%q,"enabled":true,"target":{"kind":"new"},"features":{"cards":true}}`, before.Revision)))
	if saved.Revision == before.Revision || !saved.Enabled || !featureOn(saved.View, "cards") ||
		saved.Target == nil || saved.Target.Kind != channel.TargetNew ||
		saved.TargetOverride == nil || saved.TargetOverride.Mode != channel.TargetOverrideTopics {
		t.Fatalf("Feishu PUT detail = %+v", saved)
	}
	rec := channelAPIRequest(t, s, http.MethodPut, "/api/v1/channels/feishu", "full",
		fmt.Sprintf(`{"expected_revision":%q,"enabled":false,"target":{"kind":"main"}}`, before.Revision))
	assertChannelUpdateStatus(t, rec, http.StatusConflict, "settings_moved")
	restarted := newServiceOn(t, f, s.store())
	if current := getChannelDetail(t, restarted, channel.Feishu); configureCalls != 1 || current.Revision != saved.Revision {
		t.Fatalf("configure calls=%d, saved revision=%q, current=%+v", configureCalls, saved.Revision, current)
	}
}

func TestChannelRevisionSeparatesSavedAndEffectiveRouting(t *testing.T) {
	s, f, _ := threadsChannelService(t, true)
	// The transport has no override. The saved mode can still split messages with topic coordinates.
	f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		return map[string]any{
			"channels": []channel.View{{
				ID: "examplechat", Kind: channel.KindIM, Source: channel.SourcePlugin, Installed: true,
				Enabled: true, Capabilities: channel.Capabilities{Threads: true},
			}},
			"target_overrides": map[string]*channel.TargetOverride{},
		}, nil
	})
	seedIntegrationsV2Preference(t, s, false)
	const path = "/api/v1/channels/examplechat"
	before := getChannelDetail(t, s, "examplechat")
	saved := channelUpdateDetail(t, channelAPIRequest(t, s, http.MethodPut, path, "full",
		fmt.Sprintf(`{"expected_revision":%q,"target":{"kind":"new"},"thread_mode":"per_group_and_topic","thread_idle_hours":12}`, before.Revision)))
	assertSaved := func(d channel.Detail) {
		t.Helper()
		if d.Target == nil || d.Target.Kind != channel.TargetNew || d.ThreadMode != channel.ThreadModePerGroupAndTopic ||
			d.ThreadIdleHours != 12 || d.Revision != saved.Revision {
			t.Fatalf("saved selection and revision = %+v", d)
		}
	}
	assertSaved(saved)
	if saved.TargetOverride == nil || saved.TargetOverride.Mode != channel.TargetOverrideGroupsAndTopics {
		t.Fatalf("PUT effective route = %+v, want groups_and_topics", saved.TargetOverride)
	}
	current := getChannelDetail(t, s, "examplechat")
	assertSaved(current)
	if current.TargetOverride == nil || current.TargetOverride.Mode != saved.TargetOverride.Mode {
		t.Fatalf("GET effective route = %+v, PUT effective route = %+v", current.TargetOverride, saved.TargetOverride)
	}
}
