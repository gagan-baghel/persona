//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// trackSettingsService is the health hub's assistant on a registry it can write, with qa-kind and a track of it
// (qa-k) made through the API, and a conversation of that track (qa-k-chat).
func trackSettingsService(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	f := healthHub()
	f.sessions["server"] = append(f.sessions["server"], proto.Session{SessionID: "qa-k-chat", Cwd: "/home/me/.persona/tracks/qa-k",
		Assistant: true, Space: "qa-k", Title: "QA chat"})
	st := &trackKindMemStore{trackRegistryStore: &trackRegistryStore{memStore: &memStore{}}}
	s := newServiceOn(t, f, st)
	setSettings(t, s, func(v *Settings) { v.MachineID, v.Main = "server", "main-0000-0000" })
	body, _ := json.Marshal(assistantwire.TrackKindCreate{Slug: "qa-kind", Title: "QA kind", Config: qaKindConfig()})
	if w := serve(s, http.MethodPost, "/api/v1/assistant/track-kinds", string(body)); w.Code != http.StatusCreated {
		t.Fatalf("create qa-kind: %d %s", w.Code, w.Body)
	}
	if w := serve(s, http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"qa-k","kind":"qa-kind","title":"QA track"}`); w.Code != http.StatusCreated {
		t.Fatalf("create qa-k: %d %s", w.Code, w.Body)
	}
	return s, f
}

// scheduledTasks are the assistant's scheduled tasks as it keeps them.
func scheduledTasks(t *testing.T, s *Service) []schedule.Task {
	t.Helper()
	sc, err := s.schedule().LockedSchedule(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Mu.Unlock()
	return slices.Clone(sc.Tasks)
}

// A kind made of config alone takes effect (#13472, acceptance item 23): a new track of it gets its rhythm as a
// scheduled task in the track; its conversations carry its default categories; its tagging looks for its focus and
// categories; a push of its conversations that is no card is held to its push cap; its processes are told its kind.
// The health space keeps all it had.
func TestTrackKindSettingsTakeEffect(t *testing.T) {
	ctx := context.Background()
	s, f := trackSettingsService(t)

	// The rhythm: one cron task in the track, a new conversation each run, on.
	var made []schedule.Task
	for _, task := range scheduledTasks(t, s) {
		if task.Space == "qa-k" {
			made = append(made, task)
		}
	}
	if len(made) != 1 || made[0].Repeat != schedule.RepeatCron || made[0].Cron != "0 21 * * *" || !made[0].Enabled || !made[0].FreshEachRun ||
		made[0].Title != "Daily check-in" || made[0].Prompt != "Ask how the day went" || made[0].CreatedBy != trackRhythmCreatedBy {
		t.Fatalf("the rhythm's tasks: %+v", made)
	}
	// A track of a kind without rhythms gets none.
	before := len(scheduledTasks(t, s))
	if w := serve(s, http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"qa-plain","kind":"space","title":"QA plain"}`); w.Code != http.StatusCreated {
		t.Fatalf("create qa-plain: %d %s", w.Code, w.Body)
	}
	if got := len(scheduledTasks(t, s)); got != before {
		t.Errorf("a track without rhythms: %d tasks, want %d", got, before)
	}

	// Its conversations carry emotion; its tagging looks for relationships and emotion.
	if cats, _, _ := s.categoryStateIn(ctx, "", "qa-k", true); !slices.Equal(cats, []string{categoryEmotion}) {
		t.Errorf("a new conversation's categories = %v, want [emotion]", cats)
	}
	if got := s.infoTagFocus(ctx, "qa-k"); !slices.Equal(got, []string{categoryEmotion, categoryRelationships}) {
		t.Errorf("tag focus = %v", got)
	}
	if got := s.trackKindOf(ctx, "qa-k"); got != "qa-kind" {
		t.Errorf("kind = %q", got)
	}

	// notify_user from the track: at most P1, whatever it asks for.
	for _, level := range []string{"", assistantwire.LevelP0, assistantwire.LevelP1} {
		args, _ := json.Marshal(map[string]string{"title": "qa note", "body": "qa body", "push_level": level})
		if out, isErr := spaceTool(t, s, "qa-k-chat", "notify_user", string(args)); isErr {
			t.Fatalf("notify_user %q: %s", level, out)
		}
	}
	p := f.pushed()
	if len(p) != 3 {
		t.Fatalf("pushes: %+v", p)
	}
	// A push sent without a level keeps "" (the hub derives P1 for it); P0 and P1 both reach the hub as P1.
	for i, want := range []string{"", assistantwire.LevelP1, assistantwire.LevelP1} {
		if p[i].Level != want {
			t.Errorf("push %d: level %q, want %q", i, p[i].Level, want)
		}
	}
	// The main conversation's notify_user keeps its level.
	if _, isErr := spaceTool(t, s, "work-0000-0000", "notify_user", `{"title":"qa build","body":"all green","push_level":"P0"}`); isErr {
		t.Fatal("main notify_user")
	}
	if p := f.pushed(); len(p) != 4 || p[3].Level != assistantwire.LevelP0 {
		t.Errorf("the main conversation's push: %+v", p)
	}
	// A turn's finished push stays at the P2 the hub derives; a card keeps its level.
	done := Notification{Kind: assistantwire.NotifyDone, SessionID: "qa-k-chat"}
	s.capTrackPush(ctx, &done)
	card := Notification{Kind: assistantwire.NotifyInput, SessionID: "qa-k-chat", Level: assistantwire.LevelP0, Interaction: &proto.Interaction{ID: "ix-1"}}
	s.capTrackPush(ctx, &card)
	if done.Level != "" || card.Level != assistantwire.LevelP0 {
		t.Errorf("done %q, card %q", done.Level, card.Level)
	}
}

// Prepare names each directory's track kind and default categories for its processes (#13472 PERSONA_TRACK_KIND,
// #13246 PERSONA_CATEGORIES): orchestration/[] for the assistant's own, space/[health] for the health space, and a
// track's own kind and default categories for its directory.
func TestPrepareNamesTrackKind(t *testing.T) {
	ctx := context.Background()
	s, f := spaceTrackService(t)
	s.devs = spaceDevs{fleetDevs: newFleetDevs()}
	for _, c := range []struct {
		space, kind string
		cats        []string
	}{
		{"", trackKindOrchestration, []string{}},
		{SpaceHealth, trackKindHealth, []string{categoryHealth}},
		{"qa-plain", trackKindSpace, []string{}},
	} {
		f.prepared = nil
		if _, err := s.prepareSpace(ctx, "server", c.space); err != nil {
			t.Fatalf("%q: %v", c.space, err)
		}
		if len(f.prepared) != 1 || f.prepared[0]["track_kind"] != c.kind {
			t.Errorf("%q: track_kind %v, want %q", c.space, f.prepared, c.kind)
		}
		gotCats, ok := f.prepared[0]["categories"].([]any)
		if !ok || len(gotCats) != len(c.cats) {
			t.Errorf("%q: categories %#v, want %v", c.space, f.prepared[0]["categories"], c.cats)
			continue
		}
		for i, want := range c.cats {
			if gotCats[i] != want {
				t.Errorf("%q: categories[%d] = %v, want %q", c.space, i, gotCats[i], want)
			}
		}
	}
}

// A track's usage rules only tighten (#13472): a rule for "*" covers all of the track's information, one for a
// category the information carrying it or not known; the policy's switches stay on for anything stricter; with no
// rules (the health space's, the main space's) nothing changes.
func TestTrackUsageRulesTighten(t *testing.T) {
	general := infoUse{Known: true, SourceTrack: "qa-k"}
	if got := usage(general, sceneLockScreen, extensionGrant{}); got != usageAllow {
		t.Fatalf("general on the lock screen = %v", got)
	}
	all := general
	all.Rules = []assistantwire.TrackUsageRule{{Scene: "lock_screen", Category: "*", Rule: "redact"}, {Scene: "elsewhere", Category: "*", Rule: "deny"}}
	if got := usage(all, sceneLockScreen, extensionGrant{}); got != usageRedact {
		t.Errorf("a * rule on general information = %v, want redact", got)
	}
	if p := policyOf(all); !p.Redact || !p.DenyMainRead || p.ConfirmOutbound || p.NoKBWrite {
		t.Errorf("policy with * rules = %+v", p)
	}
	emotionRule := []assistantwire.TrackUsageRule{{Scene: "others", Category: categoryEmotion, Rule: "deny"}}
	for _, c := range []struct {
		info infoUse
		want usageRule
	}{
		{infoUse{Known: true, SourceTrack: "qa-k", Rules: emotionRule}, usageAllow},
		{infoUse{Categories: []string{categoryFinance}, Known: true, SourceTrack: "qa-k", Rules: emotionRule}, usageConfirm},
		{infoUse{Categories: []string{categoryEmotion}, Known: true, SourceTrack: "qa-k", Rules: emotionRule}, usageDeny},
		{infoUse{SourceTrack: "qa-k", Rules: emotionRule}, usageDeny}, // not known: it may carry emotion
	} {
		if got := usage(c.info, sceneOthers, extensionGrant{}); got != c.want {
			t.Errorf("%+v to others = %v, want %v", c.info, got, c.want)
		}
	}
	// A rule never loosens: allow over a sensitive floor keeps the floor.
	loose := infoUse{Categories: []string{categoryEmotion}, Known: true, SourceTrack: "qa-k",
		Rules: []assistantwire.TrackUsageRule{{Scene: "kb_write", Category: "*", Rule: "allow"}}}
	if got := usage(loose, sceneKBWrite, extensionGrant{}); got != usageDeny {
		t.Errorf("a looser rule = %v, want deny", got)
	}
	// Every scene and every kind of information: without rules usage is the assistant's own.
	for _, sc := range scenes {
		for _, info := range []infoUse{{Known: true}, {Categories: []string{categoryHealth}, Known: true}, {}} {
			if usage(info, sc, extensionGrant{}) != baseUsage(info, sc, extensionGrant{}) {
				t.Errorf("scene %v, %+v: rules-free usage changed", sc, info)
			}
		}
	}
}

// The track's rules reach the call sites through its registry entry: a track whose kind redacts the lock screen for
// everything redacts its pushes, without a sensitive category; the health space and the main space are unchanged.
func TestTrackUsageRulesReachPolicy(t *testing.T) {
	ctx := context.Background()
	s, _ := trackKindService(t)
	healthBefore := s.trackPolicy(ctx, SpaceHealth)
	focusBefore := s.infoTagFocus(ctx, SpaceHealth)
	cfg := validKind()
	cfg.Usage = []assistantwire.TrackUsageRule{{Scene: "lock_screen", Category: "*", Rule: "redact"}}
	body, _ := json.Marshal(assistantwire.TrackKindCreate{Slug: "qa-quiet", Title: "QA quiet", Config: cfg})
	if w := serve(s, http.MethodPost, "/api/v1/assistant/track-kinds", string(body)); w.Code != http.StatusCreated {
		t.Fatalf("create qa-quiet: %d %s", w.Code, w.Body)
	}
	if w := serve(s, http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"qa-q","kind":"qa-quiet","title":"QA q"}`); w.Code != http.StatusCreated {
		t.Fatalf("create qa-q: %d %s", w.Code, w.Body)
	}
	if p := s.trackPolicy(ctx, "qa-q"); p != (TrackPolicy{Redact: true}) {
		t.Errorf("qa-q's policy = %+v, want redact only", p)
	}
	if p := s.exitPolicy(ctx, "qa words", "", "qa-q"); !p.Redact {
		t.Errorf("qa-q's exit policy = %+v, want redact", p)
	}
	if s.trackPolicy(ctx, "") != (TrackPolicy{}) || s.trackPolicy(ctx, SpaceHealth) != healthBefore ||
		!reflect.DeepEqual(s.infoTagFocus(ctx, SpaceHealth), focusBefore) || !slices.Equal(focusBefore, []string{categoryHealth}) {
		t.Error("the main or the health space changed")
	}
	if s.anyTrackCapped(ctx) {
		t.Error("no track caps its pushes")
	}
}

// Kind configs (#13472): the built-in ones are valid; every field takes only its options; a newer schema is not
// enabled; a field this manager does not know is refused.
func TestKindConfigValidation(t *testing.T) {
	for slug, c := range builtinKindConfigs() {
		got, err := normalKindConfig(c)
		if err != nil || !reflect.DeepEqual(got, c) {
			t.Errorf("built-in %s: %v (%+v)", slug, err, got)
		}
	}
	bad := map[string]func(c *assistantwire.TrackKindConfig){
		"template":     func(c *assistantwire.TrackKindConfig) { c.Template = "odd" },
		"context":      func(c *assistantwire.TrackKindConfig) { c.Context = "everything" },
		"supervision":  func(c *assistantwire.TrackKindConfig) { c.Supervision = "boss" },
		"assembly":     func(c *assistantwire.TrackKindConfig) { c.Assembly = "" },
		"push_cap":     func(c *assistantwire.TrackKindConfig) { c.Attention.PushCap = "P9" },
		"deep_default": func(c *assistantwire.TrackKindConfig) { c.Attention.DeepDefault = "deeper" },
		"enter_mode":   func(c *assistantwire.TrackKindConfig) { c.Attention.EnterMode = "always" },
		"channel":      func(c *assistantwire.TrackKindConfig) { c.Channels = []string{"broadcast"} },
		"category":     func(c *assistantwire.TrackKindConfig) { c.DefaultCategories = []string{"passwords"} },
		"tag_focus":    func(c *assistantwire.TrackKindConfig) { c.TagFocus = []string{"someday"} },
		"icon":         func(c *assistantwire.TrackKindConfig) { c.Sidebar.Icon = "heart.fill" },
		"workdir_root": func(c *assistantwire.TrackKindConfig) { c.WorkDirRoot = "../escape" },
		"schema":       func(c *assistantwire.TrackKindConfig) { c.Schema = assistantwire.TrackKindSchema + 1 },
		"cron": func(c *assistantwire.TrackKindConfig) {
			c.Rhythms = []assistantwire.TrackRhythm{{Title: "Weekly", Cron: "every monday", Prompt: "Review", TopicPolicy: "new"}}
		},
		"tz": func(c *assistantwire.TrackKindConfig) {
			c.Rhythms = []assistantwire.TrackRhythm{{Title: "Weekly", Cron: "0 9 * * 1", TZ: "Mars/Olympus", Prompt: "Review", TopicPolicy: "new"}}
		},
		"topic_policy": func(c *assistantwire.TrackKindConfig) {
			c.Rhythms = []assistantwire.TrackRhythm{{Title: "Weekly", Cron: "0 9 * * 1", Prompt: "Review", TopicPolicy: "sometimes"}}
		},
	}
	for name, change := range bad {
		c := validKind()
		change(&c)
		if _, err := normalKindConfig(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	c := validKind()
	c.Rhythms = []assistantwire.TrackRhythm{{Title: "Weekly", Cron: "0 9 * * 1", TZ: "UTC", Prompt: "Review the week", TopicPolicy: "continue", Enabled: true}}
	c.DefaultCategories = []string{"finance", "finance"}
	got, err := normalKindConfig(c)
	if err != nil || !slices.Equal(got.DefaultCategories, []string{"finance"}) {
		t.Errorf("a valid rhythm and categories: %v %+v", err, got.DefaultCategories)
	}
	if _, err := parseKindConfig([]byte(`{"schema": 2, "whatever": true}`)); !errors.Is(err, errKindSchema) {
		t.Errorf("a newer schema: %v, want errKindSchema", err)
	}
	raw, _ := json.Marshal(validKind())
	withExtra := strings.Replace(string(raw), `{`, `{"later_field": 1, `, 1)
	if _, err := parseKindConfig([]byte(withExtra)); err == nil {
		t.Error("a field this manager does not know: accepted")
	}
	if got, err := parseKindConfig(raw); err != nil || !reflect.DeepEqual(got, validKind()) {
		t.Errorf("a stored config reads back: %v", err)
	}

}

// Usage: a kind or a track only tightens how information is used, never loosens it; "*" covers the
// strictest category.
func TestKindUsageOnlyTightens(t *testing.T) {
	for _, tc := range []struct {
		scene, category, rule string
		ok                    bool
	}{
		{"elsewhere", "finance", "deny", true},
		{"elsewhere", "finance", "minimal", true},
		{"elsewhere", "finance", "relevant", false},
		{"elsewhere", "*", "relevant", false},
		{"elsewhere", "*", "redact", true},
		{"source_track", "*", "allow", true},
		{"source_track", "health", "confirm", true},
		{"lock_screen", "emotion", "allow", false},
		{"lock_screen", "emotion", "redact", true},
		{"others", "legal_id", "redact", false},
		{"others", "legal_id", "confirm", true},
		{"kb_write", "*", "confirm", false},
		{"kb_write", "*", "deny", true},
		{"extension", "relationships", "deny", true},
		{"nowhere", "finance", "deny", false},
		{"elsewhere", "passwords", "deny", false},
		{"elsewhere", "finance", "sometimes", false},
	} {
		err := tightensUsage(assistantwire.TrackUsageRule{Scene: tc.scene, Category: tc.category, Rule: tc.rule})
		if (err == nil) != tc.ok {
			t.Errorf("%s/%s/%s: %v, want ok=%v", tc.scene, tc.category, tc.rule, err, tc.ok)
		}
	}
}

// A track's override (#13472): only the fields a track may set, the sidebar's icon only; its usage comes on top of
// its kind's; attention changes only the fields given.
func TestTrackOverride(t *testing.T) {
	kind := validKind()
	kind.Usage = []assistantwire.TrackUsageRule{{Scene: "kb_write", Category: "*", Rule: "deny"}}
	got, err := effectiveTrackConfig(kind, trackTemplateSpace, []string{"finance"},
		[]byte(`{"domain":"work","projects":["demo","demo"],"context":"engineering","supervision":"leaders","attention": {"push_cap": "P2"}, "usage": [{"scene": "lock_screen", "category": "*", "rule": "redact"}], "sidebar": {"icon": "wallet"}, "capture_target": false}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Domain != "work" || !slices.Equal(got.Projects, []string{"demo"}) || got.Context != "engineering" || got.Supervision != "leaders" || got.Attention.PushCap != "P2" || got.Attention.DeepDefault != "quick" || len(got.Usage) != 2 || got.Sidebar.Icon != "wallet" ||
		got.Sidebar.Group != "spaces" || got.CaptureTarget || !slices.Equal(got.DefaultCategories, []string{"finance"}) {
		t.Errorf("effective = %+v", got)
	}
	for _, o := range []string{
		`{"template": "health"}`,
		`{"default_categories": ["health"]}`,
		`{"supervision": "invalid"}`,
		`{"sidebar": {"group": "elsewhere"}}`,
		`{"usage": [{"scene": "elsewhere", "category": "*", "rule": "allow"}]}`,
		`{"attention": {"push_cap": "P7"}}`,
		`[1, 2]`,
	} {
		if _, err := effectiveTrackConfig(kind, trackTemplateSpace, nil, []byte(o)); err == nil {
			t.Errorf("override %s: accepted", o)
		}
	}
	if _, err := effectiveTrackConfig(kind, "odd", nil, nil); err == nil {
		t.Error("an unknown template: accepted")
	}
}

// trackKindService is an assistant on a store with a registry it can write.
func trackKindService(t *testing.T) (*Service, *trackKindMemStore) {
	t.Helper()
	st := &trackKindMemStore{trackRegistryStore: &trackRegistryStore{memStore: &memStore{}}}
	return newServiceOn(t, newFakeHub(), st), st
}
