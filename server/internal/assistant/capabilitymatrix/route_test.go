package capabilitymatrix

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type routeSnapshotSource struct {
	privateMarker string
	reads         atomic.Int32
	snapshot      assistantwire.CapabilityMatrixSnapshot
}

func (s *routeSnapshotSource) read(context.Context) assistantwire.CapabilityMatrixSnapshot {
	s.reads.Add(1)
	return s.snapshot
}

func TestDefaultOffDoesNotReadSnapshot(t *testing.T) {
	t.Parallel()
	if DefaultEnabled || SettingKey != "assistant.capability_matrix" {
		t.Fatalf("exposure defaults changed: enabled=%v key=%q", DefaultEnabled, SettingKey)
	}
	for _, tc := range []struct {
		name    string
		enabled func(context.Context) bool
	}{
		{name: "unset"},
		{name: "explicit false", enabled: func(context.Context) bool { return false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &routeSnapshotSource{snapshot: assistantwire.CapabilityMatrixSnapshot{}}
			mux := http.NewServeMux()
			RegisterRoutes(func(pattern string, handler http.HandlerFunc) { mux.Handle(pattern, handler) }, tc.enabled, source.read)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/capability-matrix", nil))
			if w.Code != http.StatusNotFound || source.reads.Load() != 0 {
				t.Fatalf("status=%d reads=%d, want 404 without a read", w.Code, source.reads.Load())
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control=%q", w.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestEnabledRouteReturnsOnlyTheTypedSnapshot(t *testing.T) {
	t.Parallel()
	healthy := assistantwire.CapabilityMatrixSnapshot{ModelConfigured: true, LauncherInstalled: true, HubOnline: true, PushEnabled: true, ChannelConnected: true}
	source := &routeSnapshotSource{privateMarker: "private fixture marker", snapshot: healthy}
	mux := http.NewServeMux()
	RegisterRoutes(func(pattern string, handler http.HandlerFunc) { mux.Handle(pattern, handler) }, func(context.Context) bool { return true }, source.read)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/capability-matrix", nil))
	if w.Code != http.StatusOK || source.reads.Load() != 1 {
		t.Fatalf("status=%d reads=%d", w.Code, source.reads.Load())
	}
	if strings.Contains(w.Body.String(), source.privateMarker) {
		t.Fatalf("response leaked a private source value: %s", w.Body.String())
	}
	var got assistantwire.CapabilityMatrix
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if want := Build(healthy); !reflect.DeepEqual(got, want) {
		t.Fatalf("response=%+v, want %+v", got, want)
	}
}

func TestRouteRejectsWritesAndMissingSourcesWithoutReading(t *testing.T) {
	t.Parallel()
	source := &routeSnapshotSource{}
	handler := Handler(func(context.Context) bool { return true }, source.read)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/capability-matrix", strings.NewReader(`{"enabled":true}`)))
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodGet || source.reads.Load() != 0 {
		t.Fatalf("POST status=%d Allow=%q reads=%d", w.Code, w.Header().Get("Allow"), source.reads.Load())
	}
	w = httptest.NewRecorder()
	Handler(func(context.Context) bool { return true }, nil).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/capability-matrix", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing source status=%d, want 503", w.Code)
	}
}

func TestConcurrentReadsAreIndependent(t *testing.T) {
	t.Parallel()
	source := &routeSnapshotSource{snapshot: assistantwire.CapabilityMatrixSnapshot{ModelConfigured: true, LauncherInstalled: true, HubOnline: true, PushEnabled: true, ChannelConnected: true}}
	handler := Handler(func(context.Context) bool { return true }, source.read)
	const readers = 16
	done := make(chan struct{}, readers)
	for range readers {
		go func() {
			defer func() { done <- struct{}{} }()
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/capability-matrix", nil))
			if w.Code != http.StatusOK {
				t.Errorf("status=%d", w.Code)
			}
		}()
	}
	for range readers {
		<-done
	}
	if got := source.reads.Load(); got != readers {
		t.Fatalf("reads=%d, want %d", got, readers)
	}
}
