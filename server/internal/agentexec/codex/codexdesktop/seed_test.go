package codexdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestRecoverSeedRejectsChangedThread(t *testing.T) {
	for _, tc := range []struct {
		name, method, reply string
		afterResume         bool
	}{
		{"missing queue", "thread/queue/list", "{}", false},
		{"more pages", "thread/queue/list", `{"data":[],"nextCursor":"more"}`, false},
		{"new submission", "thread/queue/list", `{"data":[{}]}`, true},
		{"wrong origin", "thread/read", `{"thread":{"id":"original","originator":"other","turns":[]}}`, false},
		{"different thread", "thread/resume", `{"thread":{"id":"other","originator":"persona","turns":[]}}`, true},
		{"missing history", "thread/resume", `{"thread":{"id":"original","originator":"persona"}}`, true},
		{"new turn", "thread/resume", `{"thread":{"id":"original","originator":"persona","turns":[{}]}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resumed, injected := false, false
			call := func(method string, params, result any) error {
				var reply string
				switch method {
				case "thread/queue/list":
					reply = `{"data":[]}`
				case "thread/read", "thread/resume":
					resumed = method == "thread/resume"
					reply = `{"thread":{"id":"original","originator":"persona","turns":[]}}`
				default:
					t.Fatalf("unexpected %s", method)
				}
				if method == tc.method && resumed == tc.afterResume {
					reply = tc.reply
					injected = true
				}
				return json.Unmarshal([]byte(reply), result)
			}
			if err := RecoverSeed(t.Context(), call, "original", "persona", "model", ""); err == nil || !injected || resumed != tc.afterResume {
				t.Fatalf("recovery: %v, injected=%v, resumed=%v", err, injected, resumed)
			}
		})
	}
}

func TestSeedEffortRequiresCompleteCatalog(t *testing.T) {
	offline := errors.New("unavailable")
	call := func(method string, params, result any) error {
		if method != "model/list" {
			t.Fatalf("unexpected %s", method)
		}
		return offline
	}
	if err := CheckSeedEffort(t.Context(), call, "model", "low"); !errors.Is(err, offline) {
		t.Fatalf("catalog failure: %v", err)
	}
	if err := CheckSeedEffort(t.Context(), call, "model", ""); err != nil {
		t.Fatal(err)
	}
}

func TestNativeSeedQueueReceipts(t *testing.T) {
	pages := 0
	call := func(_ context.Context, method string, params, result any) error {
		switch method {
		case "thread/queue/list":
			pages++
			if pages == 1 {
				return json.Unmarshal([]byte(`{"data":[],"nextCursor":"next"}`), result)
			}
			if params.(queueListParams).Cursor != "next" {
				t.Fatal("lost cursor")
			}
			return json.Unmarshal([]byte(`{"data":[{"clientUserMessageId":"wanted"}]}`), result)
		case "thread/queue/add":
			return json.Unmarshal([]byte(`{"queuedSubmission":{"id":"queued","clientUserMessageId":"other"}}`), result)
		default:
			t.Fatalf("unexpected %s", method)
			return nil
		}
	}
	if found, err := SubmissionPending(t.Context(), call, "thread", "wanted"); err != nil || !found || pages != 2 {
		t.Fatalf("pending=%v, pages=%d: %v", found, pages, err)
	}
	if err := AddSubmission(t.Context(), call, "thread", "wanted", SteerInput("hello")); err == nil {
		t.Fatal("accepted another message's receipt")
	}
}
