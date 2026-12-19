package weeklyreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

type fixture struct {
	*service
	host    *exttest.Host
	handler http.Handler
	storage *memoryStore
	start   func() *service
	stop    context.CancelFunc
	pushes  chan ext.NotifyRequest
	api     *http.ServeMux
}

func answer[Input, Output any](host *exttest.Host, method string, fn func(Input) (Output, error)) {
	host.Answer(method, func(raw json.RawMessage) (any, error) {
		var input Input
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		return fn(input)
	})
}

func testService(test *testing.T, now time.Time) *fixture {
	test.Helper()
	fixture := &fixture{service: newService(), storage: &memoryStore{entries: make(map[string]wire.StorageEntry), blobs: make(map[string][]byte)}, api: http.NewServeMux(), pushes: make(chan ext.NotifyRequest, 20)}
	fixture.now = func() time.Time { return now }
	fixture.api.HandleFunc("POST /api/v1/notify", func(out http.ResponseWriter, req *http.Request) {
		var push ext.NotifyRequest
		if err := json.NewDecoder(req.Body).Decode(&push); err != nil {
			test.Error(err)
		}
		fixture.pushes <- push
		writeJSON(out, 200, wire.NotifyResult{Sent: true})
	})
	server := httptest.NewServer(fixture.api)
	test.Cleanup(server.Close)
	program := fixture.program()
	fixture.handler = program.HTTP
	program.Init = func(ctx context.Context, init *ext.Init, hub *ext.Hub) (map[string]any, error) {
		lifetime, cancel := context.WithCancel(ctx)
		fixture.stop = cancel
		fixture.start = func() *service {
			running := newService()
			running.now = fixture.now
			_, err := running.program().Init(lifetime, init, hub)
			must(test, err)
			test.Cleanup(func() { cancel(); running.workers.Wait() })
			return running
		}
		fixture.hub, fixture.loc, fixture.lang = hub, now.Location(), init.Hub.Locale
		client, err := init.HubHTTPClient()
		fixture.client = client
		close(fixture.ready)
		return nil, err
	}
	fixture.host = exttest.StartWith(test, Manifest, exttest.Serve(test, program), func(init *wire.InitializeParams) {
		init.Hub.URL, init.Hub.Token, init.Hub.Locale, init.Hub.Timezone = server.URL, "fixture", "en", now.Location().String()
	})
	test.Cleanup(func() { fixture.stop(); fixture.workers.Wait() })
	fixture.storage.install(fixture.host)
	fixture.host.Answer("hub.context", func(json.RawMessage) (any, error) {
		return wire.HubInfo{Timezone: now.Location().String(), Locale: "en", Capabilities: []string{"notify_occurrences"}}, nil
	})
	answer(fixture.host, "activity.read", func(query wire.ActivityReadParams) (wire.ActivityReadResult, error) {
		return activityResult(query), nil
	})
	answer(fixture.host, "style.resolve", func(place wire.StylePlace) (wire.StyleResolution, error) {
		return wire.StyleResolution{Surface: string(place.Surface), Level: wire.StyleLevelNone}, nil
	})
	answer(fixture.host, "appointments.availability", func(query wire.AppointmentQuery) (wire.AppointmentAvailability, error) {
		return wire.AppointmentAvailability{Timezone: now.Location().String(), Booking: wire.AppointmentBooking{State: wire.AppointmentStateAbsent}, Conflicts: []time.Time{}}, nil
	})
	return fixture
}

func activityResult(query wire.ActivityReadParams) wire.ActivityReadResult {
	return wire.ActivityReadResult{Selector: wire.ActivityReadResultSelector(query.Selector),
		Hours: []wire.ActivityHour{}, Words: []wire.ActivityOwnerWord{}, AgentWords: []wire.ActivityAgentWord{},
		Conclusions: []wire.ActivityConclusion{}, Days: []wire.ActivityChatDay{}, Projects: []wire.ActivityProjectLine{}, Meetings: []wire.ActivityMinutes{}}
}

type memoryStore struct {
	mu           sync.Mutex
	entries      map[string]wire.StorageEntry
	blobs        map[string][]byte
	seq          int
	transactions [][]wire.StorageOperation
}

func (store *memoryStore) install(host *exttest.Host) {
	answer(host, "storage.request", func(wire.StorageEmptyParams) (wire.StorageRequestResult, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		store.seq++
		return wire.StorageRequestResult{RequestID: fmt.Sprintf("req-%d", store.seq)}, nil
	})
	answer(host, "storage.get", func(query wire.StorageKeyParams) (wire.StorageEntry, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		row, found := store.entries[query.Key]
		if !found {
			return row, &ext.Error{Code: "not_found"}
		}
		return row, nil
	})
	answer(host, "storage.list", func(query wire.StorageListParams) (wire.StorageListResult, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		result := wire.StorageListResult{Items: []wire.StorageMutationItem{}}
		for key, row := range store.entries {
			if strings.HasPrefix(key, query.Prefix) {
				result.Items = append(result.Items, wire.StorageMutationItem{Key: key, Revision: row.Revision})
			}
		}
		slices.SortFunc(result.Items, func(left, right wire.StorageMutationItem) int { return strings.Compare(left.Key, right.Key) })
		if len(result.Items) > query.Limit {
			result.More = true
			result.Items = result.Items[:query.Limit]
		}
		return result, nil
	})
	answer(host, "storage.transaction", store.commit)
	answer(host, "storage.blob.create", func(request wire.StorageBlobCreateParams) (wire.StorageBlobCreateResult, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		store.blobs[request.RequestID] = nil
		return wire.StorageBlobCreateResult{Handle: request.RequestID}, nil
	})
	answer(host, "storage.blob.write", func(request wire.StorageBlobWriteParams) (wire.StorageBlobWriteResult, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		chunk, err := ext.StorageValue(request.Data)
		if err != nil || request.Offset != len(store.blobs[request.Handle]) {
			return wire.StorageBlobWriteResult{}, errors.New("invalid chunk")
		}
		store.blobs[request.Handle] = append(store.blobs[request.Handle], chunk...)
		return wire.StorageBlobWriteResult{Bytes: len(store.blobs[request.Handle])}, nil
	})
	answer(host, "storage.blob.finish", func(request wire.StorageBlobMutateParams) (wire.StorageBlobFinishResult, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		return wire.StorageBlobFinishResult{Handle: request.Handle, Bytes: len(store.blobs[request.Handle]), Complete: true}, nil
	})
	answer(host, "storage.blob.read", func(request wire.StorageBlobReadParams) (wire.StorageBlobReadResult, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		raw := store.blobs[request.Handle]
		end := min(len(raw), request.Offset+request.Limit)
		encoded, err := ext.StorageBytes(raw[request.Offset:end])
		return wire.StorageBlobReadResult{Data: encoded, Offset: request.Offset, Bytes: len(raw), Eof: end == len(raw)}, err
	})
	answer(host, "storage.blob.delete", func(request wire.StorageBlobMutateParams) (wire.StorageDeleteResult, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		delete(store.blobs, request.Handle)
		return wire.StorageDeleteResult{Deleted: true}, nil
	})
}

func (store *memoryStore) commit(request wire.StorageTransactionParams) (wire.StorageTransactionResult, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	result := wire.StorageTransactionResult{Items: []wire.StorageMutationItem{}}
	for _, op := range request.Operations {
		if op.Revision != nil && *op.Revision != store.entries[op.Key].Revision {
			return result, &ext.Error{Code: "storage_conflict"}
		}
		if _, err := ext.StorageValue(op.Data); err != nil {
			return result, err
		}
	}
	store.transactions = append(store.transactions, request.Operations)
	for _, op := range request.Operations {
		switch op.Kind {
		case "put":
			store.entries[op.Key] = wire.StorageEntry{Revision: request.RequestID, Data: op.Data}
		case "delete":
			delete(store.entries, op.Key)
		case "check":
		default:
			return result, errors.New("unexpected storage operation")
		}
		result.Items = append(result.Items, wire.StorageMutationItem{Key: op.Key, Revision: store.entries[op.Key].Revision, Deleted: op.Kind == "delete"})
	}
	return result, nil
}

func sampleReview() reviewData {
	return reviewData{ID: weekID("2026-W49"), Title: "Week 49 review", State: reviewStateReady, Version: 1, From: "2026-11-28T00:00:00Z", To: "2026-12-04T17:00:00Z", UpdatedAt: "2026-12-04T17:01:00Z", Pages: []reviewPage{{Title: "Summary", Kind: reviewPageKindSummary, Lead: "A week of work"}}}
}

func must(test *testing.T, err error) {
	test.Helper()
	if err != nil {
		test.Fatal(err)
	}
}

func (fixture *fixture) send(test *testing.T, method, path, body string, status int, roles ...string) []byte {
	test.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if len(roles) == 0 {
		roles = []string{"full"}
	}
	for _, role := range roles {
		request.Header.Add("X-Persona-Role", role)
	}
	recorder := httptest.NewRecorder()
	fixture.handler.ServeHTTP(recorder, request)
	if recorder.Code != status || !json.Valid(recorder.Body.Bytes()) {
		test.Fatalf("%s %s: wanted %d, got %d %.200s", method, path, status, recorder.Code, recorder.Body.String())
	}
	if status >= 400 {
		var problem httpFailure
		must(test, json.Unmarshal(recorder.Body.Bytes(), &problem))
		if problem.Error == "" || problem.Code == "" {
			test.Fatalf("empty error: %s", recorder.Body.String())
		}
	}
	return recorder.Body.Bytes()
}
