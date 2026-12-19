package weeklyreview

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestRegionalSettingsWithoutRestart(test *testing.T) {
	// The manager names "Local" while the user's zone is unknown (extmgr userLocation); no name or a bad one reads UTC.
	for zone, want := range map[string]*time.Location{"": time.UTC, "Invalid/Zone": time.UTC, "Local": time.Local} {
		if got := location(zone); got != want {
			test.Fatalf("%q read %v, want %v", zone, got, want)
		}
	}
	fixture := testService(test, friday)
	ctx := test.Context()
	initial := fixture.current(ctx)
	fixture.host.Answer("hub.context", func(json.RawMessage) (any, error) { return wire.HubInfo{Locale: "ja", Timezone: "Asia/Tokyo"}, nil })
	var review reviewData
	must(test, json.Unmarshal(fixture.send(test, "POST", collection, "", 202), &review))
	if !strings.HasSuffix(review.To, "T02:00:00+09:00") || review.Title != textFor("ja", "title", arguments{"week": "49"}) {
		test.Fatalf("stale preparation: %+v", review)
	}
	if initial.lang != "en" || initial.loc != time.UTC {
		test.Fatal("changed an in-flight operation's clock or language")
	}
	var group sync.WaitGroup
	for _, name := range []string{"UTC", "Asia/Shanghai", "America/New_York"} {
		group.Go(func() {
			current := fixture.current(ctx).inZone(name)
			if current.lang != "ja" || current.loc.String() != name {
				test.Errorf("wrong local clock: %s %s", current.lang, current.loc)
			}
		})
	}
	group.Wait()
	fixture.host.Answer("hub.context", func(json.RawMessage) (any, error) { return wire.HubInfo{Locale: "en", Timezone: "Invalid/Zone"}, nil })
	if current := fixture.current(ctx); current.loc != time.UTC || current.lang != "en" {
		test.Fatal("invalid live zone did not fall back to UTC")
	}
	fixture.host.Answer("hub.context", func(json.RawMessage) (any, error) { return wire.HubInfo{Locale: "en", Timezone: "Local"}, nil })
	if current := fixture.current(ctx); current.loc != time.Local || current.lang != "en" {
		test.Fatal("the manager's local fallback was not followed")
	}
}

func TestNotifyTransportNegotiatedBeforeSending(test *testing.T) {
	fixture := testService(test, friday)
	ctx := test.Context()
	alert := func() error {
		return fixture.push(ctx, sampleReview(), "remind", friday, "remind_title", "remind_push_body", false)
	}
	legacy := make(chan ext.NotifyRequest, 2)
	answer(fixture.host, "notify.compat", func(request ext.NotifyRequest) (struct{}, error) { legacy <- request; return struct{}{}, nil })
	fixture.host.Answer("hub.context", func(json.RawMessage) (any, error) { return wire.HubInfo{Capabilities: []string{"notify_compat"}}, nil })
	must(test, alert())
	if len(legacy) != 1 || len(fixture.pushes) != 0 {
		test.Fatal("legacy alert also went to HTTP")
	}
	got := <-legacy
	if got.Destination == nil || got.Destination.Review != "2026-W49" || got.OccurrenceKey != "remind:2026-W49:2026-12-04T17:00:00Z" {
		test.Fatalf("lost destination or occurrence: %+v", got)
	}
	fixture.host.Answer("hub.context", func(json.RawMessage) (any, error) { return wire.HubInfo{}, nil })
	if alert() == nil || len(legacy) != 0 || len(fixture.pushes) != 0 {
		test.Fatal("sent without a negotiated transport")
	}
	fixture.host.Answer("hub.context", func(json.RawMessage) (any, error) {
		return wire.HubInfo{Capabilities: []string{"notify_occurrences"}}, nil
	})
	must(test, alert())
	fixture.checkPush(test, string(got.OccurrenceKey), "P2")
	requests := make(chan ext.NotifyRequest, 2)
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		var request ext.NotifyRequest
		if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
			test.Error(err)
		}
		requests <- request
		if len(requests) == 1 {
			panic(http.ErrAbortHandler)
		}
		writeJSON(out, 200, wire.NotifyResult{Duplicate: true, Reason: "already_accepted"})
	}))
	defer server.Close()
	client, err := ext.NewHubHTTPClient(server.URL, "fixture")
	must(test, err)
	fixture.client = client
	if err := alert(); err == nil || len(legacy) != 0 || len(requests) != 1 {
		test.Fatal("ambiguous HTTP result was retried or downgraded")
	}
	must(test, alert())
	if len(requests) != 2 || (<-requests).OccurrenceKey != (<-requests).OccurrenceKey || len(legacy) != 0 {
		test.Fatal("retry did not reuse the occurrence")
	}
	fixture.host.Answer("hub.context", func(json.RawMessage) (any, error) { return nil, errors.New("not connected") })
	if alert() == nil || len(legacy) != 0 || len(requests) != 0 {
		test.Fatal("sent after failed negotiation")
	}
}
