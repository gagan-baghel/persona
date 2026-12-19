package devices

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

type liveRepliesBatchStore struct {
	*memStore
	batchCalls  int
	singleCalls int
}

func (s *liveRepliesBatchStore) PutSetting(ctx context.Context, key string, value any) error {
	s.singleCalls++
	return s.memStore.PutSetting(ctx, key, value)
}

func (s *liveRepliesBatchStore) PutSettings(ctx context.Context, values map[string]any) error {
	s.batchCalls++
	for key, value := range values {
		if err := s.memStore.PutSetting(ctx, key, value); err != nil {
			return err
		}
	}
	return nil
}

func TestLiveRepliesValidatesConflictsAndUsesBatchSettings(t *testing.T) {
	h := newTestDevices(t)
	herdrMac(t, h, "mac", false)
	store := &liveRepliesBatchStore{memStore: h.opts.Store.(*memStore)}
	h.opts.Store = store
	mux := h.Handler(http.NotFoundHandler())

	code, out := call(t, mux, "PUT", "/api/v1/machines/mac/live-replies", `{"on":false,"engines":{"claude":true}}`)
	message, _ := out["error"].(string)
	if code != http.StatusBadRequest || !strings.Contains(message, "engines.claude") {
		t.Fatalf("conflicting on and engines.claude: code=%d body=%v", code, out)
	}
	code, out = call(t, mux, "PUT", "/api/v1/machines/mac/live-replies", `{"engines":{"mystery":false}}`)
	message, _ = out["error"].(string)
	if code != http.StatusBadRequest || !strings.Contains(message, "mystery") || strings.Contains(message, "need_engines") {
		t.Fatalf("unknown engine: code=%d body=%v", code, out)
	}
	if store.batchCalls != 0 || store.singleCalls != 0 {
		t.Fatalf("invalid requests wrote settings: batches=%d singles=%d", store.batchCalls, store.singleCalls)
	}

	code, out = call(t, mux, "PUT", "/api/v1/machines/mac/live-replies", `{"on":false,"engines":{"claude":false,"agy":false}}`)
	if code != http.StatusOK {
		t.Fatalf("matching on and engines.claude: code=%d body=%v", code, out)
	}
	if store.batchCalls != 1 || store.singleCalls != 0 {
		t.Fatalf("multi-engine write: batches=%d singles=%d, want one batch", store.batchCalls, store.singleCalls)
	}
	for _, key := range []string{liveRepliesKey("mac"), liveRepliesEngineKey("mac", "agy")} {
		var on bool
		if ok, err := store.Setting(context.Background(), key, &on); !ok || err != nil || on {
			t.Fatalf("stored %s: ok=%v err=%v on=%v", key, ok, err, on)
		}
	}
}
