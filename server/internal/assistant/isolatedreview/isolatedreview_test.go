package isolatedreview_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/isolatedreview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

type stubFleet struct {
	connected []string
	pending   []string
	err       error
}

func (f *stubFleet) Summary(id string) (devices.Summary, bool) {
	for _, c := range f.connected {
		if c == id {
			return devices.Summary{ID: id, Online: true}, true
		}
	}
	return devices.Summary{}, false
}

func (f *stubFleet) ConnectedNodeIDs() []string { return f.connected }

func (f *stubFleet) PendingMachineIDs(context.Context) ([]string, error) { return f.pending, f.err }

func (*stubFleet) CallNode(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
	return nil, errors.New("unexpected CallNode")
}

func TestDynamicMaxTokens(t *testing.T) {
	for _, tc := range []struct {
		name     string
		modelMax int
		fallback int
		ceiling  int
		want     int
	}{
		{"uses model catalog limit", 4096, 8192, 16384, 4096},
		{"clamps large model limit to ceiling", 65536, 8192, 16384, 16384},
		{"falls back when unknown", 0, 8192, 16384, 8192},
		{"clamps tiny model limit to 512", 128, 8192, 16384, 512},
		{"clamps tiny fallback to 512", 0, 100, 16384, 512},
		{"clamps fallback above ceiling", 0, 32768, 16384, 16384},
		{"clamps low ceiling to 512", 4096, 8192, 128, 512},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := isolatedreview.DynamicMaxTokens(ai.Config{ModelMaxOutputTokens: tc.modelMax}, tc.fallback, tc.ceiling)
			if got != tc.want {
				t.Fatalf("DynamicMaxTokens = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestAPIReviewerZeroToolsIsolatedSessionAndDynamicTokens(t *testing.T) {
	var seenMaxTokens []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens  int             `json:"max_tokens"`
			System     string          `json:"system"`
			Messages   []ai.Message    `json:"messages"`
			Tools      json.RawMessage `json:"tools"`
			ToolChoice json.RawMessage `json:"tool_choice"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if len(body.Tools) != 0 || len(body.ToolChoice) != 0 {
			t.Errorf("expected zero tools, got tools=%s tool_choice=%s", body.Tools, body.ToolChoice)
		}
		seenMaxTokens = append(seenMaxTokens, body.MaxTokens)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"model":"reviewer-model","stop_reason":"end_turn","content":[{"type":"text","text":"{\"ok\":true}"}]}`)
	}))
	defer srv.Close()

	reviewer := isolatedreview.NewAPIReviewer(nil, func(context.Context) (ai.Config, error) {
		return ai.Config{
			API:                  "messages",
			BaseURL:              srv.URL,
			APIKey:               "fixture-key",
			Model:                "reviewer-model",
			ModelMaxOutputTokens: 3072,
		}, nil
	}, ai.New)

	r1, err := reviewer.Review(t.Context(), assistantwire.IsolatedReviewRequest{
		System:         "review strictly",
		User:           "plan payload",
		FallbackTokens: 8192,
		CeilingTokens:  16384,
	})
	if err != nil {
		t.Fatalf("first Review failed: %v", err)
	}
	r2, err := reviewer.Review(t.Context(), assistantwire.IsolatedReviewRequest{
		System:         "review strictly",
		User:           "plan payload",
		FallbackTokens: 8192,
		CeilingTokens:  16384,
	})
	if err != nil {
		t.Fatalf("second Review failed: %v", err)
	}
	if !strings.HasPrefix(string(r1.SessionID), "so_") || !strings.HasPrefix(string(r2.SessionID), "so_") {
		t.Fatalf("expected so_* isolated session IDs, got %q and %q", r1.SessionID, r2.SessionID)
	}
	if r1.SessionID == r2.SessionID {
		t.Fatalf("expected distinct isolated session IDs per call, both were %q", r1.SessionID)
	}
	if len(seenMaxTokens) != 2 || seenMaxTokens[0] != 3072 || seenMaxTokens[1] != 3072 {
		t.Fatalf("expected dynamic max_tokens=3072, got %v", seenMaxTokens)
	}
}

func TestAPIReviewerRejectsLauncherAndUntrustedViaMachine(t *testing.T) {
	launcherReviewer := isolatedreview.NewAPIReviewer(nil, func(context.Context) (ai.Config, error) {
		return ai.Config{RunLauncher: "claude", ViaMachine: "m1"}, nil
	}, ai.New)
	if _, err := launcherReviewer.Review(t.Context(), assistantwire.IsolatedReviewRequest{User: "x"}); !errors.Is(err, isolatedreview.ErrUnavailable) {
		t.Fatalf("RunLauncher error = %v, want ErrUnavailable", err)
	}

	fleet := &stubFleet{connected: []string{"m1"}, pending: []string{"m1"}}
	viaReviewer := isolatedreview.NewAPIReviewer(fleet, func(context.Context) (ai.Config, error) {
		return ai.Config{BaseURL: "https://fixture.example", APIKey: "k", Model: "m", ViaMachine: "m1"}, nil
	}, ai.New)
	if _, err := viaReviewer.Review(t.Context(), assistantwire.IsolatedReviewRequest{User: "x"}); !errors.Is(err, isolatedreview.ErrUnavailable) {
		t.Fatalf("untrusted ViaMachine error = %v, want ErrUnavailable", err)
	}
}

func TestLocalReviewerStubReturnsUnsupported(t *testing.T) {
	stub := isolatedreview.NewLocalReviewerStub()
	if _, err := stub.RunZeroTool(t.Context(), assistantwire.IsolatedReviewRequest{User: "hi"}); !errors.Is(err, isolatedreview.ErrLocalReviewerUnsupported) {
		t.Fatalf("stub error = %v, want ErrLocalReviewerUnsupported", err)
	}
	wrapped := isolatedreview.NewLocalReviewer(nil)
	if _, err := wrapped.Review(t.Context(), assistantwire.IsolatedReviewRequest{User: "hi"}); !errors.Is(err, isolatedreview.ErrLocalReviewerUnsupported) {
		t.Fatalf("wrapped nil error = %v, want ErrLocalReviewerUnsupported", err)
	}
}

func TestGenericCatalogSelection(t *testing.T) {
	c := isolatedreview.NewCatalog[string](assistantwire.ModelBinding{Provider: "launcher.b", Model: "m2"}, nil, nil)
	c.Offer(extwire.WebBundleReviewOption{
		WebBundleReviewerSelection: extwire.WebBundleReviewerSelection{Provider: "launcher.a", Model: "m1"},
		Direct:                     true,
	}, func(b extwire.WebBundleReviewerSelection) (wireids.MachineID, string, error) {
		return "", "run-a:" + b.Model, nil
	})
	c.Offer(extwire.WebBundleReviewOption{
		WebBundleReviewerSelection: extwire.WebBundleReviewerSelection{Provider: "launcher.b", Model: "m1"},
		Direct:                     true,
	}, func(b extwire.WebBundleReviewerSelection) (wireids.MachineID, string, error) {
		return "", "run-b:" + b.Model, nil
	})
	_, run, err := c.Select(nil)
	if err != nil || run != "run-b:m2" {
		t.Fatalf("Select(nil) = %q, %v; want run-b:m2", run, err)
	}
	_, run, err = c.Select(&extwire.WebBundleReviewerSelection{Provider: "launcher.a", Model: "m3"})
	if err != nil || run != "run-a:m3" {
		t.Fatalf("Select(explicit) = %q, %v; want run-a:m3", run, err)
	}
	if _, _, err := c.Select(&extwire.WebBundleReviewerSelection{Provider: "missing"}); !errors.Is(err, isolatedreview.ErrInvalidReviewer) {
		t.Fatalf("Select(missing) err = %v, want ErrInvalidReviewer", err)
	}
}
