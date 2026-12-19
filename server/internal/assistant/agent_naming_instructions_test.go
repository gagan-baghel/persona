//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/agentnaming"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentNameTextEvidenceAndProvenance(t *testing.T) {
	for _, title := range []string{"请检查导出", "你是只读审查助手", "帮我整理购物清单", "参考已有配置", "这个如果发布后出错怎么办", "Please check export", "You are a review assistant", "Could you check export", "/goal check export", strings.Repeat("x", 41)} {
		if !agentnaming.BadName(title, "") {
			t.Errorf("instruction not recognized: %q", title)
		}
	}
	for _, source := range []proto.TitleSource{proto.TitleSourceAuto, proto.TitleSourceRuntime, proto.TitleSourcePrompt} {
		c := proto.Session{SessionID: "s1", Title: "增加每周备份", TitleSource: source}
		want := source == proto.TitleSourcePrompt
		if got := agentnaming.Due(namingPrefs(Settings{}), agentnaming.Record{}, c, time.Now()); got != want {
			t.Errorf("copied first-message provenance %s: due=%v want=%v", source, got, want)
		}
	}
	for _, title := range []string{"◑ Claude Code", "请检查导出", strings.Repeat("x", 80)} {
		for _, source := range []proto.TitleSource{proto.TitleSourceUnknown, proto.TitleSourceManual} {
			s, f, calls := namingFixture(t, func(w http.ResponseWriter, r *http.Request) { namingReply(w, "Fix export") })
			c := f.sessions["server"][0]
			c.Title, c.TitleSource = title, source
			if s.agentNaming().TryName(context.Background(), "server", c, time.Now()) || calls.Load() != 0 || c.TitleSource != source {
				t.Fatalf("protected source %s admitted or rewritten", source)
			}
		}
	}
}

func TestAgentNameFailureLogsStaticReason(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		answer       func(http.ResponseWriter, *http.Request)
		noDialogue   bool
	}{
		{"provider", "model_call_failed", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(502)
			_, _ = w.Write([]byte("private-provider-token private-instruction"))
		}, false},
		{"invalid", "invalid_name", func(w http.ResponseWriter, r *http.Request) { namingReply(w, "<private-instruction>") }, false},
		{"empty", "no_dialogue", func(w http.ResponseWriter, r *http.Request) { namingReply(w, "Fix export") }, true},
		{"truncated", "model_output_truncated", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"private-instruction"}],"stop_reason":"max_tokens"}`))
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _ := namingFixture(t, tc.answer)
			if tc.noDialogue {
				f.items = nil
			}
			var lines []string
			s.logf = func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
			c := f.sessions["server"][0]
			if !s.agentNaming().TryName(context.Background(), "server", c, time.Now()) {
				t.Fatal("failed naming not attempted")
			}
			log := strings.Join(lines, "\n")
			if strings.Contains(log, "private-") {
				t.Fatalf("unsafe failure log: %s", log)
			}
			rec := s.agentNaming().LedgerRecord(agentnaming.Key("server", "s1"))
			wantFailures := 1
			if tc.noDialogue {
				wantFailures = 0
			}
			if rec.Failures != wantFailures || rec.LastFailure != tc.reason || rec.Changes != 0 {
				t.Fatalf("failure reason not retained: got %+v, want failures=%d reason=%q", rec, wantFailures, tc.reason)
			}
			t.Log(log)
		})
	}
}
