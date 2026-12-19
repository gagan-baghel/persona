package botcard

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/larkmeetingwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestBuildMeetingCardLiveInitialAndUpdated(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	start := time.Date(2026, 12, 7, 6, 0, 0, 0, time.UTC) // 14:00 UTC+8

	initial := BuildMeetingCard(i18n.En, larkmeetingwire.MeetingCard{
		State:       larkmeetingwire.MeetingCardRecording,
		RecordingID: "11111111-1111-4111-8111-111111111111",
		WebBase:     "https://hub.example.test",
		Location:    loc,
		Title:       "Q4 Architecture Review",
		StartedAt:   start,
		Elapsed:     20 * time.Second,
		Attendees:   []string{"Alice", "Bob", "Alice"},
	})
	rawInit := initial.JSON()
	if err := ValidateCardNesting(rawInit); err != nil {
		t.Fatalf("initial card nesting invalid: %v", err)
	}
	if err := ValidateOverflowActions(rawInit); err != nil {
		t.Fatalf("initial card overflow invalid: %v", err)
	}
	if initial.Header == nil || initial.Header.Template != Blue || initial.Header.Title.Content != "Q4 Architecture Review" {
		t.Fatalf("unexpected initial header: %+v", initial.Header)
	}
	if initial.Config == nil || !initial.Config.UpdateMulti {
		t.Fatalf("initial card must enable update_multi for PATCH updates: %+v", initial.Config)
	}
	for _, want := range []string{
		"Recording",
		"2026-12-07 14:00 · <1m",
		"**Attendees:** Alice, Bob",
		"Recording in progress. Key points will appear here",
		"https://hub.example.test/kb/recordings/11111111-1111-4111-8111-111111111111",
		"View in Persona",
	} {
		if !strings.Contains(rawInit, want) {
			t.Errorf("initial live card missing %q:\n%s", want, rawInit)
		}
	}

	// Updated card mid-meeting with topics, highlights, and shared material.
	updated := BuildMeetingCard(i18n.En, larkmeetingwire.MeetingCard{
		State:       larkmeetingwire.MeetingCardRecording,
		RecordingID: "11111111-1111-4111-8111-111111111111",
		WebBase:     "https://hub.example.test",
		Location:    loc,
		Title:       "Q4 Architecture Review",
		StartedAt:   start,
		Elapsed:     25 * time.Minute,
		Attendees:   []string{"Alice", "Bob", "Carol"},
		Topics: []larkmeetingwire.MeetingCardTopic{
			{Title: "Storage migration", State: larkmeetingwire.MeetingCardTopicDone, Note: "Rollout starts next week"},
			{Title: "API rate limits", State: larkmeetingwire.MeetingCardTopicCurrent, Note: "Debating per-tenant burst cap"},
			{Title: "Observability", State: larkmeetingwire.MeetingCardTopicOpen},
		},
		Highlights: []string{
			"Keep v1 endpoints compatible through Q1.",
			"Carol will benchmark the new cache tier by Friday.",
		},
		Materials: []larkmeetingwire.MeetingCardMaterial{
			{
				N:      1,
				Kind:   recordingwire.ArtifactDoc,
				Title:  "Migration Spec",
				URL:    "https://docs.example.test/docx/spec123",
				Sharer: "Alice",
			},
			{
				N:        2,
				Kind:     recordingwire.ArtifactImage,
				Title:    "architecture.png",
				Sharer:   "Bob",
				HasImage: true,
			},
			{
				N:                3,
				Kind:             recordingwire.ArtifactDoc,
				Title:            "Restricted Budget",
				URL:              "https://docs.example.test/sheet/budget",
				UnreadableReason: "bot does not have access to this document",
			},
		},
	})
	rawUpd := updated.JSON()
	if err := ValidateCardNesting(rawUpd); err != nil {
		t.Fatalf("updated card nesting invalid: %v", err)
	}
	if strings.Contains(rawUpd, "Recording in progress. Key points will appear here") {
		t.Errorf("updated card should hide waiting note once live notes exist")
	}
	for _, want := range []string{
		"2026-12-07 14:00 · 25m",
		"Alice, Bob, Carol",
		"✓ Storage migration — Rollout starts next week",
		"▶ **API rate limits** — Debating per-tenant burst cap",
		"○ Observability",
		"Keep v1 endpoints compatible through Q1.",
		"[Doc] [Migration Spec](https://docs.example.test/docx/spec123) · Alice",
		"[Image] [architecture.png](https://hub.example.test/kb/recordings/11111111-1111-4111-8111-111111111111) · Bob",
		"bot does not have access to this document",
	} {
		if !strings.Contains(rawUpd, want) {
			t.Errorf("updated live card missing %q:\n%s", want, rawUpd)
		}
	}
}

func TestBuildMeetingCardTranscribingAndFinal(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	end := start.Add(45 * time.Minute)

	transcribing := BuildMeetingCard(i18n.En, larkmeetingwire.MeetingCard{
		State:       larkmeetingwire.MeetingCardTranscribing,
		RecordingID: "22222222-2222-4222-8222-222222222222",
		WebBase:     "https://hub.example.test",
		Location:    loc,
		Title:       "Release Readiness",
		StartedAt:   start,
		EndedAt:     end,
		Elapsed:     45 * time.Minute,
		Highlights:  []string{"Release cut set for Thursday 18:00."},
	})
	rawTr := transcribing.JSON()
	if transcribing.Header == nil || transcribing.Header.Template != Wathet {
		t.Fatalf("transcribing header template = %+v, want %q", transcribing.Header, Wathet)
	}
	if !strings.Contains(rawTr, "Transcribing") || !strings.Contains(rawTr, "09:00–09:45 · 45m") || !strings.Contains(rawTr, "Finalizing transcript") {
		t.Fatalf("unexpected transcribing card:\n%s", rawTr)
	}

	final := BuildMeetingCard(i18n.En, larkmeetingwire.MeetingCard{
		State:       larkmeetingwire.MeetingCardFinal,
		RecordingID: "22222222-2222-4222-8222-222222222222",
		WebBase:     "https://hub.example.test",
		Location:    loc,
		Title:       "Release Readiness",
		StartedAt:   start,
		EndedAt:     end,
		Elapsed:     45 * time.Minute,
		Attendees:   []string{"Alice", "Bob"},
		Headline:    "Team approved the v2.4 release for Thursday.",
		Conclusions: []string{
			"Ship v2.4 on Thursday after load tests pass.",
			"Defer secondary index rebuild to next sprint.",
		},
		Decisions: []string{
			"Ship v2.4 on Thursday after load tests pass.", // duplicate of conclusion should be deduplicated
			"Freeze schema changes until Monday.",
		},
		Actions: []larkmeetingwire.MeetingCardAction{
			{Who: "Alice", What: "Run soak test on staging", By: "Wednesday"},
			{What: "Publish changelog notes"},
		},
		OpenItems: []string{"Confirm on-call handoff order."},
		Materials: []larkmeetingwire.MeetingCardMaterial{
			{N: 1, Kind: recordingwire.ArtifactDoc, Title: "Release Checklist", URL: "https://docs.example.test/docx/chk", Sharer: "Alice", Cited: true},
			{N: 2, Kind: recordingwire.ArtifactImage, Title: "latency-chart.png", Sharer: "Bob", HasImage: true},
		},
	})
	rawFinal := final.JSON()
	if err := ValidateCardNesting(rawFinal); err != nil {
		t.Fatalf("final card nesting invalid: %v", err)
	}
	if final.Header == nil || final.Header.Template != Green {
		t.Fatalf("final header template = %+v, want %q", final.Header, Green)
	}
	for _, want := range []string{
		"Minutes",
		"Team approved the v2.4 release for Thursday.",
		"**Core conclusions**",
		"Ship v2.4 on Thursday after load tests pass.",
		"**Decisions**",
		"Freeze schema changes until Monday.",
		"**Action items**",
		"**Alice:** Run soak test on staging (Wednesday)",
		"- Publish changelog notes",
		"**Open questions**",
		"Confirm on-call handoff order.",
		"**Referenced material**",
		"[Doc] [Release Checklist](https://docs.example.test/docx/chk) · Alice",
		"[Image] [latency-chart.png](https://hub.example.test/kb/recordings/22222222-2222-4222-8222-222222222222) · Bob",
		"Open full minutes",
		"mode=sidebar-semi",
	} {
		if !strings.Contains(rawFinal, want) {
			t.Errorf("final card missing %q:\n%s", want, rawFinal)
		}
	}
	if strings.Count(rawFinal, "Ship v2.4 on Thursday after load tests pass.") != 1 {
		t.Errorf("duplicate conclusion/decision should appear once:\n%s", rawFinal)
	}
}

func TestBuildMeetingCardMissingPiecesAndLocales(t *testing.T) {
	// Missing title, attendees, notes, materials, and WebBase across en, zh-Hans, ja.
	for _, tc := range []struct {
		lang       i18n.Lang
		wantTitle  string
		wantRec    string
		wantEnded  string
		wantFinal  string
		wantNoText string
	}{
		{i18n.En, "Online meeting", "Recording", "Ended", "Minutes", "No speech was captured"},
		{i18n.ZhHans, "线上会议", "录制中", "已结束", "会议纪要", "未采集到可用于生成纪要的语音内容"},
		{i18n.Ja, "オンライン会議", "録音中", "終了", "議事録", "議事録を作成できる音声はありませんでした"},
	} {
		recCard := BuildMeetingCard(tc.lang, larkmeetingwire.MeetingCard{State: larkmeetingwire.MeetingCardRecording})
		if recCard.Header.Title.Content != tc.wantTitle {
			t.Errorf("lang=%s default title = %q, want %q", tc.lang, recCard.Header.Title.Content, tc.wantTitle)
		}
		rawRec := recCard.JSON()
		if !strings.Contains(rawRec, tc.wantRec) {
			t.Errorf("lang=%s recording card missing state %q:\n%s", tc.lang, tc.wantRec, rawRec)
		}
		if strings.Contains(rawRec, "open_url") {
			t.Errorf("lang=%s card without WebBase should omit open_url button", tc.lang)
		}

		endedCard := BuildMeetingCard(tc.lang, larkmeetingwire.MeetingCard{State: larkmeetingwire.MeetingCardEnded})
		rawEnd := endedCard.JSON()
		if endedCard.Header.Template != Grey || !strings.Contains(rawEnd, tc.wantEnded) || !strings.Contains(rawEnd, tc.wantNoText) {
			t.Errorf("lang=%s ended card unexpected:\n%s", tc.lang, rawEnd)
		}

		finalEmpty := BuildMeetingCard(tc.lang, larkmeetingwire.MeetingCard{State: larkmeetingwire.MeetingCardFinal})
		rawFin := finalEmpty.JSON()
		if finalEmpty.Header.Template != Green || !strings.Contains(rawFin, tc.wantFinal) {
			t.Errorf("lang=%s empty final card unexpected:\n%s", tc.lang, rawFin)
		}
	}
}

func TestBuildMeetingCardEscapesHostileMarkdownAndClampsOversize(t *testing.T) {
	manyConclusions := make([]string, 30)
	for i := range manyConclusions {
		manyConclusions[i] = strings.Repeat("Long conclusion text <script> *bold* ", 40)
	}
	manyActions := make([]larkmeetingwire.MeetingCardAction, 30)
	for i := range manyActions {
		manyActions[i] = larkmeetingwire.MeetingCardAction{
			Who:  "User<1>",
			What: strings.Repeat("Follow up on [item] ", 30),
			By:   "2026-12-10",
		}
	}
	manyMaterials := make([]larkmeetingwire.MeetingCardMaterial, 20)
	for i := range manyMaterials {
		manyMaterials[i] = larkmeetingwire.MeetingCardMaterial{
			N:      i + 1,
			Kind:   recordingwire.ArtifactDoc,
			Title:  "Spec [v1] <draft>",
			URL:    "javascript:alert(1)", // unsafe scheme must NOT become a link
			Sharer: "Alice*Ops",
		}
	}

	card := BuildMeetingCard(i18n.En, larkmeetingwire.MeetingCard{
		State:       larkmeetingwire.MeetingCardFinal,
		RecordingID: "33333333-3333-4333-8333-333333333333",
		WebBase:     "https://hub.example.test",
		Title:       "Sync *with* <tags>",
		StartedAt:   time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
		Elapsed:     95 * time.Minute,
		Conclusions: manyConclusions,
		Actions:     manyActions,
		Materials:   manyMaterials,
	})
	raw := card.JSON()
	if len(raw) > assistantwire.AnswerCardMaxBytes {
		t.Fatalf("oversize card exceeded Feishu limit: %d > %d", len(raw), assistantwire.AnswerCardMaxBytes)
	}
	if strings.Contains(raw, "javascript:alert") {
		t.Fatalf("unsafe URL scheme leaked into card:\n%s", raw)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("card JSON invalid: %v", err)
	}

	safe := BuildMeetingSafeCard(i18n.ZhHans, larkmeetingwire.MeetingCard{
		State:       larkmeetingwire.MeetingCardFinal,
		RecordingID: "33333333-3333-4333-8333-333333333333",
		WebBase:     "https://hub.example.test",
		Title:       "secret@example.com",
		StartedAt:   time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
		Elapsed:     60 * time.Minute,
	})
	rawSafe := safe.JSON()
	if strings.Contains(rawSafe, "secret@example.com") {
		t.Fatalf("safe fallback card must not echo raw title:\n%s", rawSafe)
	}
	if !strings.Contains(rawSafe, "打开完整纪要") {
		t.Fatalf("safe fallback card missing Persona open button:\n%s", rawSafe)
	}
}

func TestBuildMeetingCardAttendanceSwitch(t *testing.T) {
	base := larkmeetingwire.MeetingCard{
		State:       larkmeetingwire.MeetingCardRecording,
		RecordingID: "rec-voice-1",
		Title:       "Product Sync",
		WebBase:     "https://hub.example.com",
	}

	// Protocol 1 (CanSpeak: false) must hide speaking mode controls completely.
	p1JSON := BuildMeetingCard(i18n.En, base).JSON()
	if strings.Contains(p1JSON, "meeting_attendance") {
		t.Fatalf("protocol 1 card unexpectedly showed attendance button: %s", p1JSON)
	}

	// Non-recording states hide speaking mode controls even if CanSpeak is set.
	for _, st := range []larkmeetingwire.MeetingCardState{
		larkmeetingwire.MeetingCardTranscribing,
		larkmeetingwire.MeetingCardEnded,
		larkmeetingwire.MeetingCardFinal,
	} {
		d := base
		d.State = st
		d.CanSpeak = true
		d.Attendance = larkmeetingwire.MeetingCardAttendanceParticipant
		if j := BuildMeetingCard(i18n.En, d).JSON(); strings.Contains(j, "meeting_attendance") {
			t.Fatalf("state %s unexpectedly showed attendance button: %s", st, j)
		}
	}

	// Recording + CanSpeak: true renders listener -> participant and participant -> listener toggle in all locales.
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		listener := base
		listener.CanSpeak = true
		listener.Attendance = larkmeetingwire.MeetingCardAttendanceListener
		lj := BuildMeetingCard(lang, listener).JSON()
		if !strings.Contains(lj, `"a":"meeting_attendance"`) || !strings.Contains(lj, `"to":"participant"`) || !strings.Contains(lj, `"rec":"rec-voice-1"`) {
			t.Fatalf("lang=%s listener card missing participant toggle: %s", lang, lj)
		}

		participant := base
		participant.CanSpeak = true
		participant.Attendance = larkmeetingwire.MeetingCardAttendanceParticipant
		pj := BuildMeetingCard(lang, participant).JSON()
		if !strings.Contains(pj, `"a":"meeting_attendance"`) || !strings.Contains(pj, `"to":"listener"`) || !strings.Contains(pj, `"rec":"rec-voice-1"`) {
			t.Fatalf("lang=%s participant card missing listener toggle: %s", lang, pj)
		}
	}
}

// A meeting Persona can only listen to (#28501): while it records, the card says so and why, in every locale, with no
// switch; once it can speak the switch is back, and other states say nothing.
func TestBuildMeetingCardListenOnly(t *testing.T) {
	base := larkmeetingwire.MeetingCard{
		State:            larkmeetingwire.MeetingCardRecording,
		RecordingID:      "rec-listen-1",
		Title:            "Product Sync",
		WebBase:          "https://hub.example.com",
		SpeakUnavailable: recordingwire.SpeakRealtimeRefused,
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		j := BuildMeetingCard(lang, base).JSON()
		want := i18n.T(lang, "botcard-meeting.listen_only_realtime_refused")
		if !strings.Contains(j, want) || strings.Contains(j, "meeting_attendance") {
			t.Fatalf("lang=%s refused card wants %q and no switch: %s", lang, want, j)
		}
		outdated := base
		outdated.SpeakUnavailable = recordingwire.SpeakVoiceOutdated
		if j := BuildMeetingCard(lang, outdated).JSON(); !strings.Contains(j, i18n.T(lang, "botcard-meeting.listen_only_voice_outdated")) ||
			strings.Contains(j, "meeting_attendance") {
			t.Fatalf("lang=%s card for an outdated voice extension lacks its line or shows the switch: %s", lang, j)
		}
		unknown := base
		unknown.SpeakUnavailable = "something_new"
		if j := BuildMeetingCard(lang, unknown).JSON(); !strings.Contains(j, i18n.T(lang, "botcard-meeting.listen_only")) {
			t.Fatalf("lang=%s card for an unknown reason lacks the plain listen-only line: %s", lang, j)
		}
	}
	if i18n.T(i18n.En, "botcard-meeting.listen_only_realtime_refused") == i18n.T(i18n.ZhHans, "botcard-meeting.listen_only_realtime_refused") {
		t.Fatal("the listen-only line is not translated")
	}

	canSpeak := base
	canSpeak.CanSpeak = true
	canSpeak.Attendance = larkmeetingwire.MeetingCardAttendanceListener
	if j := BuildMeetingCard(i18n.En, canSpeak).JSON(); !strings.Contains(j, `"a":"meeting_attendance"`) ||
		strings.Contains(j, i18n.T(i18n.En, "botcard-meeting.listen_only_realtime_refused")) {
		t.Fatalf("a card that can speak shows the switch and no listen-only line: %s", j)
	}
	ended := base
	ended.State = larkmeetingwire.MeetingCardEnded
	if j := BuildMeetingCard(i18n.En, ended).JSON(); strings.Contains(j, i18n.T(i18n.En, "botcard-meeting.listen_only_realtime_refused")) {
		t.Fatalf("an ended card still says listen only: %s", j)
	}
}
