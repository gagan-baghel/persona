package lark

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestBotGroupReplyVisibleWriteObservation(t *testing.T) {
	t.Run("handoff observes raw text before header/footer wrapping without blocking or leaking prose", func(t *testing.T) {
		s, posts := handoffReady(t)
		ctx := context.Background()
		if err := s.chat().handoffPut(ctx, &handoffRecord{
			ID: "bh_obs_dirty", ChatID: "oc_group", SenderName: "Bo",
			Question: "status?", ExpiresAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.chat().handoffPut(ctx, &handoffRecord{
			ID: "bh_obs_clean", ChatID: "oc_group", SenderName: "Bo",
			Question: "status?", ExpiresAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}

		resDirty := s.layer.HandoffToolCall(ctx, "bh_obs_dirty", botGroupReplyTool,
			json.RawMessage(`{"text":"Checked oc_a1b2c3d4e5 and task 305132802."}`))
		if resDirty.IsError || resDirty.Content[0].Text != "posted" {
			t.Fatalf("dirty handoff must stay observation-only and post cleanly: %+v", resDirty)
		}
		resClean := s.layer.HandoffToolCall(ctx, "bh_obs_clean", botGroupReplyTool,
			json.RawMessage(`{"text":"Everything is green now."}`))
		if resClean.IsError || resClean.Content[0].Text != "posted" {
			t.Fatalf("clean handoff failed: %+v", resClean)
		}
		if len(*posts) != 2 {
			t.Fatalf("posts = %d, want 2", len(*posts))
		}
		if body, _ := (*posts)[0]["text"].(string); !strings.Contains(body, "Checked oc_a1b2c3d4e5 and task 305132802.") {
			t.Fatalf("handoff observation mutated posted text: %q", body)
		}

		s.tmu.Lock()
		var obsLogs []string
		for _, line := range s.logs {
			if strings.Contains(line, "visiblewrite") {
				obsLogs = append(obsLogs, line)
			}
		}
		s.tmu.Unlock()
		if len(obsLogs) != 1 {
			t.Fatalf("expected 1 visiblewrite log (dirty only), got %d: %v", len(obsLogs), obsLogs)
		}
		if !strings.Contains(obsLogs[0], "surface=handoff") ||
			!strings.Contains(obsLogs[0], "BARE_LABELED_ENTITY_ID:1") ||
			!strings.Contains(obsLogs[0], "RAW_INTERNAL_HANDLE:1") {
			t.Fatalf("unexpected handoff visiblewrite log: %s", obsLogs[0])
		}
		for _, forbidden := range []string{"oc_a1b2c3d4e5", "305132802", "Checked"} {
			if strings.Contains(obsLogs[0], forbidden) {
				t.Fatalf("handoff visiblewrite log leaked raw prose/ID %q: %s", forbidden, obsLogs[0])
			}
		}
	})

	t.Run("guest observes raw text before footer wrapping without blocking or leaking prose", func(t *testing.T) {
		s, posts := guestReady(t)
		ctx := context.Background()
		p := guestTurn("bg_obs_1", "oc_team", "om_1", "status?", nil)
		if err := s.layer.Guest(ctx, p); err != nil {
			t.Fatal(err)
		}
		waitGuest(t, s)
		rec := guestRecord(t, s, "oc_team/om_1")

		res, own := s.layer.GuestToolCall(ctx, "oc_team/om_1", rec.Session, botGroupReplyTool,
			json.RawMessage(`{"text":"Follow up with ou_a1b2c3d4e5 on !258."}`))
		if !own || res.IsError || res.Content[0].Text != "posted" {
			t.Fatalf("guest tool call must stay observation-only and post cleanly: own=%v res=%+v", own, res)
		}
		if len(*posts) == 0 {
			t.Fatal("expected guest post")
		}

		s.tmu.Lock()
		var obsLogs []string
		for _, line := range s.logs {
			if strings.Contains(line, "visiblewrite") {
				obsLogs = append(obsLogs, line)
			}
		}
		s.tmu.Unlock()
		if len(obsLogs) != 1 {
			t.Fatalf("expected 1 guest visiblewrite log, got %d: %v", len(obsLogs), obsLogs)
		}
		if !strings.Contains(obsLogs[0], "surface=guest") ||
			!strings.Contains(obsLogs[0], "BARE_MR_REF:1") ||
			!strings.Contains(obsLogs[0], "RAW_INTERNAL_HANDLE:1") {
			t.Fatalf("unexpected guest visiblewrite log: %s", obsLogs[0])
		}
		for _, forbidden := range []string{"ou_a1b2c3d4e5", "!258", "Follow up"} {
			if strings.Contains(obsLogs[0], forbidden) {
				t.Fatalf("guest visiblewrite log leaked raw prose/ID %q: %s", forbidden, obsLogs[0])
			}
		}
	})

	t.Run("transport failure emits zero visiblewrite observation logs", func(t *testing.T) {
		// Handoff transport failure
		fH, _ := feishuHub("ou_owner", time.Unix(100, 0))
		fH.answerApp(AppFeishu, assistantwire.FeishuText, func(json.RawMessage) (any, error) {
			return nil, errors.New("send failed")
		})
		fH.answerApp(AppFeishu, assistantwire.FeishuHandoffEnd, func(json.RawMessage) (any, error) {
			return map[string]any{}, nil
		})
		sH := newTestService(t, fH)
		sH.ch().hello = assistantwire.Hello{Owner: "Ada", Locale: "en"}
		ctx := context.Background()
		if err := sH.chat().handoffPut(ctx, &handoffRecord{
			ID: "bh_obs_fail", ChatID: "oc_group", SenderName: "Bo",
			Question: "status?", ExpiresAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		resH := sH.layer.HandoffToolCall(ctx, "bh_obs_fail", botGroupReplyTool,
			json.RawMessage(`{"text":"Checked oc_a1b2c3d4e5 and task 305132802."}`))
		if !resH.IsError {
			t.Fatalf("expected handoff failure tool result, got %+v", resH)
		}
		sH.tmu.Lock()
		for _, line := range sH.logs {
			if strings.Contains(line, "visiblewrite") {
				t.Fatalf("failed handoff send must emit zero visiblewrite logs, got %q", line)
			}
		}
		sH.tmu.Unlock()

		// Guest transport failure
		fG, _ := feishuHub("ou_owner", time.Unix(100, 0))
		fG.answerApp(AppFeishu, assistantwire.FeishuText, func(json.RawMessage) (any, error) {
			return nil, errors.New("guest send failed")
		})
		fG.answerApp(AppFeishu, assistantwire.FeishuGuestEnd, func(json.RawMessage) (any, error) {
			return map[string]any{}, nil
		})
		sG := newTestService(t, fG)
		sG.ch().hello = assistantwire.Hello{Owner: "Ada", Locale: "en"}
		sG.lang = "en"
		p := guestTurn("bg_obs_fail", "oc_team", "om_fail", "status?", nil)
		if err := sG.layer.Guest(ctx, p); err != nil {
			t.Fatal(err)
		}
		waitGuest(t, sG)
		rec := guestRecord(t, sG, "oc_team/om_fail")
		resG, own := sG.layer.GuestToolCall(ctx, "oc_team/om_fail", rec.Session, botGroupReplyTool,
			json.RawMessage(`{"text":"Follow up with ou_a1b2c3d4e5 on !258."}`))
		if !own || !resG.IsError {
			t.Fatalf("expected guest failure tool result, got own=%v res=%+v", own, resG)
		}
		sG.tmu.Lock()
		for _, line := range sG.logs {
			if strings.Contains(line, "visiblewrite") {
				t.Fatalf("failed guest send must emit zero visiblewrite logs, got %q", line)
			}
		}
		sG.tmu.Unlock()
	})
}
