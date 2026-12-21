package aggregatecursor_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extmgr/aggregatecursor"
)

const testCursorTTL = time.Minute

type fixtureSet struct {
	Version int           `json:"version"`
	Cases   []fixtureCase `json:"cases"`
}

type fixtureCase struct {
	Name           string          `json:"name"`
	Operation      string          `json:"operation"`
	BeforeRevision string          `json:"before_revision"`
	AfterRevision  string          `json:"after_revision"`
	ID             string          `json:"id"`
	Value          string          `json:"value"`
	Expected       fixtureExpected `json:"expected"`
}

type fixtureExpected struct {
	Status      int    `json:"status"`
	Kind        string `json:"kind"`
	ResetReason string `json:"reset_reason"`
	ErrorCode   string `json:"error_code"`
}

type fakeSource struct {
	mu          sync.Mutex
	full        assistantwire.AggregateCursorSourceResponse
	incremental assistantwire.AggregateCursorSourceResponse
	calls       int
}

func newFakeSource(initial assistantwire.AggregateCursorSourceResponse) *fakeSource {
	return &fakeSource{full: initial, incremental: initial}
}

func (f *fakeSource) ReadAggregateCursor(_ context.Context, request assistantwire.AggregateCursorSourceRequest) (assistantwire.AggregateCursorSourceResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	response := f.incremental
	if request.AfterRevision == "" {
		response = f.full
	}
	response.Changes = slices.Clone(response.Changes)
	return response, nil
}

func (f *fakeSource) setFull(response assistantwire.AggregateCursorSourceResponse) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.full = response
}

func (f *fakeSource) setIncremental(response assistantwire.AggregateCursorSourceResponse) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.incremental = response
}

func (f *fakeSource) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestAggregateCursorFixtures(t *testing.T) {
	raw, err := os.ReadFile("../../../../spec/fixtures/aggregate-cursor/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures fixtureSet
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if fixtures.Version != 1 || len(fixtures.Cases) != 6 {
		t.Fatalf("fixture version %d with %d cases", fixtures.Version, len(fixtures.Cases))
	}
	for _, tc := range fixtures.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			source := newFakeSource(assistantwire.AggregateCursorSourceResponse{
				Revision: assistantwire.AggregateCursorRevision(tc.BeforeRevision),
				Changes:  []assistantwire.AggregateCursorChange{},
			})
			handler, clock := newTestHandler(t, source)
			initial := request(t, handler, http.MethodGet, "", "")
			assertStatusAndSize(t, initial, http.StatusOK)
			initialPage := decodePage(t, initial)
			assertOpaque(t, initialPage.NextCursor)
			change := assistantwire.AggregateCursorChange{
				ID:       assistantwire.AggregateCursorItemID(tc.ID),
				Kind:     assistantwire.AggregateCursorChangeKind(tc.Operation),
				Revision: assistantwire.AggregateCursorRevision(tc.AfterRevision),
				Value:    tc.Value,
			}
			switch tc.Operation {
			case "add", "update", "remove":
				source.setIncremental(assistantwire.AggregateCursorSourceResponse{
					Revision: assistantwire.AggregateCursorRevision(tc.AfterRevision),
					Changes:  []assistantwire.AggregateCursorChange{change},
				})
			case "invalidate":
				source.setIncremental(assistantwire.AggregateCursorSourceResponse{
					Revision: assistantwire.AggregateCursorRevision(tc.AfterRevision), Invalidated: true,
				})
				source.setFull(fullChange(change))
			case "expired":
				source.setFull(fullChange(change))
				*clock = clock.Add(2 * testCursorTTL)
			case "tampered":
			default:
				t.Fatalf("unknown fixture operation %q", tc.Operation)
			}
			token := initialPage.NextCursor
			if tc.Operation == "tampered" {
				token = alteredCursor(t, token)
			}
			calls := source.callCount()
			response := request(t, handler, http.MethodGet, token, "")
			assertStatusAndSize(t, response, tc.Expected.Status)
			if tc.Expected.ErrorCode != "" {
				var failure assistantwire.AggregateCursorErrorResponse
				if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
					t.Fatal(err)
				}
				if string(failure.Error.Code) != tc.Expected.ErrorCode {
					t.Fatalf("error code %q, want %q", failure.Error.Code, tc.Expected.ErrorCode)
				}
				if source.callCount() != calls {
					t.Fatal("an altered cursor reached the source")
				}
				if strings.Contains(response.Body.String(), string(token)) {
					t.Fatal("an altered cursor was reflected")
				}
				return
			}
			page := decodePage(t, response)
			if page.NextCursor == "" || page.NextCursor == initialPage.NextCursor {
				t.Fatal("a changed or reset page did not issue a fresh cursor")
			}
			if len(page.Changes) != 1 || string(page.Changes[0].Kind) != tc.Expected.Kind ||
				page.Changes[0].Source != "source-a" || string(page.Changes[0].ID) != tc.ID {
				t.Fatalf("unexpected changes: %+v", page.Changes)
			}
			if tc.Expected.ResetReason == "" {
				if page.Reset != nil {
					t.Fatalf("unexpected reset: %+v", page.Reset)
				}
			} else if page.Reset == nil || string(page.Reset.Reason) != tc.Expected.ResetReason {
				t.Fatalf("reset %+v, want %q", page.Reset, tc.Expected.ResetReason)
			}
			if tc.Operation == "invalidate" && page.Reset.Source != "source-a" {
				t.Fatalf("invalidated source %q", page.Reset.Source)
			}
		})
	}
}

func TestDisabledByDefaultDoesNotTouchSources(t *testing.T) {
	if assistantwire.AggregateCursorDefaultEnabled {
		t.Fatal("aggregate cursor must default to off")
	}
	source := newFakeSource(assistantwire.AggregateCursorSourceResponse{Revision: "revision-off-0001"})
	registry := aggregatecursor.NewRegistry()
	if err := registry.Register("source-a", source); err != nil {
		t.Fatal(err)
	}
	handler := aggregatecursor.NewHandler(registry, newTestCodec(t), nil, nil)
	response := request(t, handler, http.MethodGet, "not-a-cursor", "")
	assertStatusAndSize(t, response, http.StatusNotFound)
	if source.callCount() != 0 {
		t.Fatal("the disabled endpoint called its source")
	}
}

func TestHandlerIsReadOnly(t *testing.T) {
	source := newFakeSource(assistantwire.AggregateCursorSourceResponse{Revision: "revision-read-0001"})
	handler, _ := newTestHandler(t, source)
	response := request(t, handler, http.MethodPost, "", "")
	assertStatusAndSize(t, response, http.StatusMethodNotAllowed)
	if response.Header().Get("Allow") != http.MethodGet || source.callCount() != 0 {
		t.Fatal("a write method reached a source or missed Allow: GET")
	}
}

func TestETagAndIfNoneMatch(t *testing.T) {
	source := newFakeSource(assistantwire.AggregateCursorSourceResponse{
		Revision: "revision-stable-0001", Changes: []assistantwire.AggregateCursorChange{},
	})
	handler, _ := newTestHandler(t, source)
	first := request(t, handler, http.MethodGet, "", "")
	assertStatusAndSize(t, first, http.StatusOK)
	page := decodePage(t, first)
	tag := first.Header().Get("ETag")
	if tag == "" {
		t.Fatal("missing ETag")
	}
	notModified := request(t, handler, http.MethodGet, page.NextCursor, "W/"+tag)
	assertStatusAndSize(t, notModified, http.StatusNotModified)
	if notModified.Body.Len() != 0 || notModified.Header().Get("ETag") != tag {
		t.Fatal("304 changed its validator or returned a body")
	}
	source.setIncremental(assistantwire.AggregateCursorSourceResponse{
		Revision: "revision-stable-0002",
		Changes: []assistantwire.AggregateCursorChange{{
			ID: "item-a", Kind: assistantwire.AggregateCursorAdd, Revision: "revision-stable-0002", Value: "new",
		}},
	})
	changed := request(t, handler, http.MethodGet, page.NextCursor, tag)
	assertStatusAndSize(t, changed, http.StatusOK)
	if changed.Header().Get("ETag") == tag {
		t.Fatal("a changed page kept its old ETag")
	}
}

func TestSourceSetChangeFallsBackToFull(t *testing.T) {
	first := newFakeSource(assistantwire.AggregateCursorSourceResponse{
		Revision: "revision-first-0001", Changes: []assistantwire.AggregateCursorChange{},
	})
	registry := aggregatecursor.NewRegistry()
	if err := registry.Register("source-a", first); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.December, 15, 8, 0, 0, 0, time.UTC)
	handler := aggregatecursor.NewHandler(registry, newTestCodec(t), func() bool { return true }, func() time.Time { return now })
	initial := request(t, handler, http.MethodGet, "", "")
	page := decodePage(t, initial)
	second := newFakeSource(fullChange(assistantwire.AggregateCursorChange{
		ID: "item-b", Kind: assistantwire.AggregateCursorAdd, Revision: "revision-second-0001", Value: "second",
	}))
	if err := registry.Register("source-b", second); err != nil {
		t.Fatal(err)
	}
	response := request(t, handler, http.MethodGet, page.NextCursor, "")
	assertStatusAndSize(t, response, http.StatusOK)
	changed := decodePage(t, response)
	if changed.Reset == nil || changed.Reset.Reason != assistantwire.AggregateCursorResetSourceSet || len(changed.Changes) != 1 {
		t.Fatalf("source set change did not reset: %+v", changed)
	}
}

func TestSourceFailureAndOversizeChangeStayBoundedAndSecretFree(t *testing.T) {
	const privateMarker = "private-source-marker"
	t.Run("source error", func(t *testing.T) {
		handler, _ := newTestHandler(t, aggregatecursor.SourceFunc(func(context.Context, assistantwire.AggregateCursorSourceRequest) (assistantwire.AggregateCursorSourceResponse, error) {
			return assistantwire.AggregateCursorSourceResponse{}, errors.New(privateMarker)
		}))
		response := request(t, handler, http.MethodGet, "", "")
		assertStatusAndSize(t, response, http.StatusBadGateway)
		if strings.Contains(response.Body.String(), privateMarker) || response.Header().Get("ETag") != "" {
			t.Fatal("a source error leaked text or gained an ETag")
		}
	})
	t.Run("oversize change", func(t *testing.T) {
		source := newFakeSource(fullChange(assistantwire.AggregateCursorChange{
			ID: "item-large", Kind: assistantwire.AggregateCursorAdd, Revision: "revision-large-0001",
			Value: strings.Repeat("x", assistantwire.AggregateCursorMaxPageBytes),
		}))
		handler, _ := newTestHandler(t, source)
		response := request(t, handler, http.MethodGet, "", "")
		assertStatusAndSize(t, response, http.StatusBadGateway)
		if strings.Contains(response.Body.String(), strings.Repeat("x", 128)) {
			t.Fatal("an oversized value was reflected")
		}
	})
}

func TestOneThousandConsecutivePollsStayWithinPageLimit(t *testing.T) {
	source := &bulkSource{values: make([]string, 1000)}
	for i := range source.values {
		source.values[i] = fmt.Sprintf("%04d-", i) + strings.Repeat("x", 700)
	}
	handler, _ := newTestHandler(t, source)
	seen := make(map[assistantwire.AggregateCursorItemID]int, len(source.values))
	var cursor assistantwire.AggregateCursorToken
	for poll := 0; poll < 1000; poll++ {
		response := request(t, handler, http.MethodGet, cursor, "")
		assertStatusAndSize(t, response, http.StatusOK)
		page := decodePage(t, response)
		if page.NextCursor == "" {
			t.Fatalf("poll %d returned no cursor", poll)
		}
		for _, change := range page.Changes {
			seen[change.ID]++
			if seen[change.ID] != 1 {
				t.Fatalf("poll %d repeated %q", poll, change.ID)
			}
		}
		cursor = page.NextCursor
	}
	if len(seen) != len(source.values) {
		t.Fatalf("received %d unique changes, want %d", len(seen), len(source.values))
	}
}

type bulkSource struct {
	values []string
}

func (s *bulkSource) ReadAggregateCursor(_ context.Context, request assistantwire.AggregateCursorSourceRequest) (assistantwire.AggregateCursorSourceResponse, error) {
	start := 0
	if request.AfterRevision != "" {
		parsed, err := strconv.Atoi(strings.TrimPrefix(string(request.AfterRevision), "stream-"))
		if err != nil || parsed < 0 || parsed > len(s.values) {
			return assistantwire.AggregateCursorSourceResponse{}, errors.New("invalid test revision")
		}
		start = parsed
	}
	end := min(start+request.MaxChanges, len(s.values))
	changes := make([]assistantwire.AggregateCursorChange, 0, end-start)
	for i := start; i < end; i++ {
		changes = append(changes, assistantwire.AggregateCursorChange{
			ID:   assistantwire.AggregateCursorItemID(fmt.Sprintf("item-%04d", i)),
			Kind: assistantwire.AggregateCursorAdd, Revision: assistantwire.AggregateCursorRevision(streamRevision(i + 1)),
			Value: s.values[i],
		})
	}
	return assistantwire.AggregateCursorSourceResponse{
		Revision: assistantwire.AggregateCursorRevision(streamRevision(end)), Changes: changes, More: end < len(s.values),
	}, nil
}

func streamRevision(position int) string {
	return fmt.Sprintf("stream-%06d", position)
}

func fullChange(change assistantwire.AggregateCursorChange) assistantwire.AggregateCursorSourceResponse {
	change.Kind = assistantwire.AggregateCursorAdd
	return assistantwire.AggregateCursorSourceResponse{
		Revision: change.Revision, Changes: []assistantwire.AggregateCursorChange{change},
	}
}

func newTestCodec(t *testing.T) *aggregatecursor.CursorCodec {
	t.Helper()
	codec, err := aggregatecursor.NewCursorCodec(bytes.Repeat([]byte{0xa5}, 32), testCursorTTL)
	if err != nil {
		t.Fatal(err)
	}
	return codec
}

func newTestHandler(t *testing.T, source aggregatecursor.Source) (*aggregatecursor.Handler, *time.Time) {
	t.Helper()
	registry := aggregatecursor.NewRegistry()
	if err := registry.Register("source-a", source); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.December, 15, 8, 0, 0, 0, time.UTC)
	handler := aggregatecursor.NewHandler(registry, newTestCodec(t), func() bool { return true }, func() time.Time { return now })
	return handler, &now
}

func request(t *testing.T, handler http.Handler, method string, cursor assistantwire.AggregateCursorToken, validator string) *httptest.ResponseRecorder {
	t.Helper()
	target := assistantwire.AggregateCursorPath
	if cursor != "" {
		target += "?cursor=" + url.QueryEscape(string(cursor))
	}
	req := httptest.NewRequest(method, target, nil)
	if validator != "" {
		req.Header.Set("If-None-Match", validator)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

func assertStatusAndSize(t *testing.T, response *httptest.ResponseRecorder, status int) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status %d, want %d: %s", response.Code, status, response.Body.String())
	}
	if response.Body.Len() > assistantwire.AggregateCursorMaxPageBytes {
		t.Fatalf("response has %d bytes, limit is %d", response.Body.Len(), assistantwire.AggregateCursorMaxPageBytes)
	}
}

func decodePage(t *testing.T, response *httptest.ResponseRecorder) assistantwire.AggregateCursorPage {
	t.Helper()
	var page assistantwire.AggregateCursorPage
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func alteredCursor(t *testing.T, token assistantwire.AggregateCursorToken) assistantwire.AggregateCursorToken {
	t.Helper()
	parts := strings.Split(string(token), ".")
	if len(parts) != 3 {
		t.Fatalf("unexpected cursor shape %q", token)
	}
	sealed, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(sealed) == 0 {
		t.Fatal("cursor payload is not encoded")
	}
	sealed[len(sealed)/2] ^= 1
	parts[1] = base64.RawURLEncoding.EncodeToString(sealed)
	return assistantwire.AggregateCursorToken(strings.Join(parts, "."))
}

func assertOpaque(t *testing.T, token assistantwire.AggregateCursorToken) {
	t.Helper()
	parts := strings.Split(string(token), ".")
	if len(parts) != 3 {
		t.Fatalf("unexpected cursor shape %q", token)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !json.Valid(payload) {
		t.Fatal("cursor payload is not signed JSON")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != 32 {
		t.Fatal("cursor has no full-size signature")
	}
	if strings.Contains(string(token), "source-a") || strings.Contains(string(token), "revision-before-0001") {
		t.Fatal("cursor exposes positions without encoding")
	}
}
