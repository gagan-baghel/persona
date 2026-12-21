package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestDiscoveryBoundsExpandedEffortMetadata(t *testing.T) {
	var raw discoveredModel
	body := fmt.Sprintf(`{"id":"model","effort":{"levels":["high","xhigh"],"via":"model_suffix","suffix_format":%q}}`, strings.Repeat("{id}", proto.MaxModelIDLen))
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	m := raw.Model()
	if m.EffortWire == nil || len(m.EffortWire.Map) != 0 {
		t.Fatal("expanded an oversized suffix template")
	}
	raw.Effort.Suffix = "{id}-{level}"
	raw.Effort.Levels = nil
	for i := 0; i < 100; i++ {
		raw.Effort.Levels = append(raw.Effort.Levels, fmt.Sprintf("level%d", i))
	}
	if got := raw.Model(); len(got.Efforts) != discoveryMaxEfforts || len(got.EffortWire.Map) != discoveryMaxEfforts {
		t.Fatal("effort metadata was not bounded")
	}
}

func TestDiscoveryPagesAndContract(t *testing.T) {
	calls := 0
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/models" || r.URL.Query().Get("limit") != "100" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected request")
		}
		if calls == 1 {
			fmt.Fprint(w, `{"data":[{"id":"gemini-test","display_name":"Recommended","family":"gemini","protocols":[{"protocol":"anthropic_messages","tier":"bridged"}],"max_input_tokens":128000,"max_tokens":8192,"capabilities":{"tools":true,"thinking":true,"images":true},"effort":{"levels":["high","xhigh"],"default":"high","via":"model_suffix","suffix_format":"{id}-{level}"}}],"has_more":true,"last_id":"gemini-test"}`)
		} else {
			if r.URL.Query().Get("after_id") != "gemini-test" {
				t.Error("missing cursor")
			}
			fmt.Fprint(w, `{"data":[{"id":"plain"}],"has_more":false}`)
		}
	}))
	defer gateway.Close()
	models, err := fetchDiscoveredModels(t.Context(), gateway.Client(), gateway.URL+"/v1/models", "test-key", "bearer", "", false)
	if err != nil || calls != 2 || len(models) != 2 {
		t.Fatalf("calls=%d models=%+v err=%v", calls, models, err)
	}
	m := models[0]
	if m.Name != "Recommended" || m.ContextWindow != 128000 || m.MaxOutputTokens != 8192 || m.Caps == nil || !m.Caps.Tools || m.Edges[0].Tier != proto.EdgeBridgedExperimental || m.EffortWire.WireModel(m.Canonical, "xhigh") != "gemini-test-xhigh" {
		t.Fatalf("contract: %+v", m)
	}
	if models[1].Canonical != "plain" || models[1].Caps != nil || len(models[1].Edges) != 0 {
		t.Fatalf("standard gateway: %+v", models[1])
	}
}

func TestDiscoveryBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"status", `private upstream detail`, 503},
		{"json", `{`, 200},
		{"missing_data", `{}`, 200},
		{"no_cursor", `{"data":[{"id":"m"}],"has_more":true}`, 200},
		{"cycle", `{"data":[{"id":"m"}],"has_more":true,"last_id":"same"}`, 200},
		{"size", `{"data":[],"padding":"` + strings.Repeat("x", discoveryMaxBytes) + `"}`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) }))
			defer gateway.Close()
			if _, err := fetchDiscoveredModels(t.Context(), gateway.Client(), gateway.URL, "secret", "", "", false); err != errModelDiscovery {
				t.Fatalf("got %v", err)
			}
		})
	}
	t.Run("total_size", func(t *testing.T) {
		var calls atomic.Int32
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("limit") == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			n := calls.Add(1)
			fmt.Fprintf(w, `{"data":[{"id":"m%d"}],"has_more":%t,"last_id":"m%d","padding":"%s"}`, n, n == 1, n, strings.Repeat("x", discoveryMaxBytes/2))
		}))
		defer gateway.Close()
		client := gateway.Client()
		tr := client.Transport.(*http.Transport).Clone()
		tr.DisableKeepAlives = true
		client.Transport = tr
		if _, err := fetchDiscoveredModels(t.Context(), client, gateway.URL, "", "", "", false); err != errModelDiscovery || calls.Load() != 2 {
			t.Fatalf("cumulative response budget: calls=%d err=%v", calls.Load(), err)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
		defer gateway.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		if _, err := fetchDiscoveredModels(ctx, gateway.Client(), gateway.URL, "secret", "", "", false); err != errModelDiscovery {
			t.Fatal(err)
		}
	})
	t.Run("redirect", func(t *testing.T) {
		reached := false
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
		defer target.Close()
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
		defer gateway.Close()
		_, err := fetchDiscoveredModels(t.Context(), gateway.Client(), gateway.URL, "secret", "", "", false)
		if err == nil || reached {
			t.Fatal("followed redirect")
		}
	})
	t.Run("pages", func(t *testing.T) {
		calls := 0
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			fmt.Fprintf(w, `{"data":[{"id":"m%d"}],"has_more":true,"last_id":"m%d"}`, calls, calls)
		}))
		defer gateway.Close()
		_, err := fetchDiscoveredModels(t.Context(), gateway.Client(), gateway.URL, "", "", "", false)
		if err == nil || calls != discoveryMaxPages {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})
}

func TestDiscoveryManualFieldsWin(t *testing.T) {
	current := []proto.ChannelModel{{Canonical: "m", Name: "My name", Caps: &proto.ModelCaps{Tools: true}}}
	upstream := []proto.ChannelModel{{Canonical: "m", Name: "Gateway", ContextWindow: 100, Caps: &proto.ModelCaps{Tools: false, Images: true}}, {Canonical: "new"}}
	got, owned := mergeOwnedDiscovery(current, nil, upstream, nil)
	if len(got) != 2 || got[0].Name != "My name" || got[0].ContextWindow != 100 || !got[0].Caps.Tools || got[0].Caps.Images {
		t.Fatalf("first merge %+v", got)
	}
	got[0].ContextWindow = 200 // owner overrides discovered field
	got[0].Caps.Images = false // owner removes discovered field
	next := []proto.ChannelModel{{Canonical: "m", Name: "Renamed", ContextWindow: 300, MaxOutputTokens: 50, Caps: &proto.ModelCaps{Tools: false, Images: true}}}
	got, _ = mergeOwnedDiscovery(got, upstream, next, owned)
	if got[0].Name != "My name" || got[0].ContextWindow != 200 || got[0].MaxOutputTokens != 50 || got[0].Caps.Images {
		t.Fatalf("refresh overwrote owner: %+v %+v", got[0], got[0].Caps)
	}
}

func TestDiscoveryPreservesMatchingManualValue(t *testing.T) {
	first := []proto.ChannelModel{{Canonical: "m", Name: "Same"}}
	got, owned := mergeOwnedDiscovery(first, nil, first, nil)
	got, _ = mergeOwnedDiscovery(got, first, []proto.ChannelModel{{Canonical: "m", Name: "Changed"}}, owned)
	if got[0].Name != "Same" {
		t.Fatal("matching manual field lost ownership")
	}
}

func TestDiscoveryConfigurationValidation(t *testing.T) {
	endpoints := []proto.ChannelEndpoint{{Protocol: proto.ProtocolOpenAIResponses}}
	for _, d := range []*proto.ModelDiscover{
		{Path: "//other.example.com/v1/models"}, {Path: "https://other.example.com/v1/models"},
		{Path: "/v1/models", Refresh: "1h"}, {Path: "/v1/models", Protocol: proto.ProtocolAnthropicMessages},
	} {
		if validModelDiscover(d, endpoints) {
			t.Fatalf("accepted unsafe discovery: %+v", d)
		}
	}
	if !validModelDiscover(&proto.ModelDiscover{Refresh: "manual"}, endpoints) {
		t.Fatal("default path rejected")
	}
}

func TestDiscoveryEndpointDeepSeekOfficialMessagesBase(t *testing.T) {
	cases := []struct {
		name     string
		channel  StoredChannel
		expected string
	}{
		{
			name: "deepseek anthropic default path",
			channel: StoredChannel{
				BaseURL:   "https://api.deepseek.com/anthropic",
				Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
			},
			expected: "https://api.deepseek.com/models",
		},
		{
			name: "deepseek anthropic v1 default path",
			channel: StoredChannel{
				BaseURL:   "https://api.deepseek.com/anthropic/v1",
				Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
			},
			expected: "https://api.deepseek.com/models",
		},
		{
			name: "deepseek anthropic trailing slash with query",
			channel: StoredChannel{
				BaseURL:     "https://api.deepseek.com/anthropic/",
				Endpoints:   []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
				ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough, Discover: &proto.ModelDiscover{Path: "/v1/models?limit=50"}},
			},
			expected: "https://api.deepseek.com/models?limit=50",
		},
		{
			name: "deepseek explicit custom path stays origin-relative",
			channel: StoredChannel{
				BaseURL:     "https://api.deepseek.com/anthropic",
				Endpoints:   []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
				ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough, Discover: &proto.ModelDiscover{Path: "/custom/models"}},
			},
			expected: "https://api.deepseek.com/custom/models",
		},
		{
			name: "other gateway anthropic prefix stays untouched",
			channel: StoredChannel{
				BaseURL:   "https://gateway.example.com/anthropic",
				Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
			},
			expected: "https://gateway.example.com/anthropic/v1/models",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := discoveryEndpoint(tc.channel)
			if err != nil {
				t.Fatalf("discoveryEndpoint(%s): %v", tc.name, err)
			}
			if got != tc.expected {
				t.Fatalf("discoveryEndpoint(%s) = %q, want %q", tc.name, got, tc.expected)
			}
		})
	}
}

func TestHourlyChannelDiscovery(t *testing.T) {
	s, _ := launcherTestService(t)
	ctx := t.Context()
	var calls atomic.Int32
	var result atomic.Value
	result.Store(`{"data":[{"id":"old"},{"id":"edited"},{"id":"hidden"},{"id":"shared","owned_by":"upstream-a"}]}`)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if result.Load() == "partial" {
			w.Header().Add("Link", "</models>; rel=first")
			w.Header().Add("Link", "</models?page=2>; rel=next")
			fmt.Fprint(w, `{"data":[{"id":"partial"}]}`)
			return
		}
		fmt.Fprint(w, result.Load())
	}))
	defer gateway.Close()
	in := proto.ChannelConfig{Name: "gw", BaseURL: gateway.URL, APIKey: "test-key",
		Endpoints:   []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed, Discover: &proto.ModelDiscover{Refresh: "hourly"}}}
	if err := s.SaveChannel(ctx, in, nil); err != nil {
		t.Fatal(err)
	}
	first := storedChannelNamedB1(t, s, "gw")
	if len(first.Models) != 4 || first.Models[3].OwnedBy != "upstream-a" {
		t.Fatalf("initial discovery: %+v", first.Models)
	}
	s.refreshHourlyChannels(ctx, true)
	if calls.Load() != 1 {
		t.Fatal("startup fetched a fresh catalog")
	}
	// A legacy client can omit the owner. Users can edit, hide and insert rows.
	in.APIKey = ""
	in.Models = []proto.ChannelModel{{Canonical: "old"}, {Canonical: "edited", Name: "Local"}, {Canonical: "shared"}, {Canonical: "manual", OwnedBy: "untrusted"}}
	if err := s.SaveChannel(ctx, in, nil); err != nil {
		t.Fatal(err)
	}
	before := storedChannelNamedB1(t, s, "gw")
	for _, body := range []string{
		`{"data":[]}`, `{"data":[{"id":"incomplete"}],"has_more":true}`,
		`{"data":[{"id":"partial"}],"next_cursor":"more"}`,
		`{"data":[{"id":"partial"}],"next_page_token":"more"}`,
		`{"data":[{"id":"partial"}],"nextPageToken":"more"}`,
		`{"data":[{"id":"partial"}],"next":"?page=2"}`,
		`{"data":[{"id":"partial"}],"next":2}`,
		`{"data":[{"id":"partial"}],"has_more":true,"last_id":"partial","next_page_token":"unsupported"}`,
		`{"data":[{"id":"partial"}],"error":"failed"}`, `invalid`, "partial", result.Load().(string),
	} {
		result.Store(body)
		s.refreshHourlyChannels(ctx, false)
		if got := storedChannelNamedB1(t, s, "gw"); got.Rev() != before.Rev() {
			t.Fatalf("failed or unchanged refresh for %q wrote a revision: %+v", body, got.Models)
		}
	}
	result.Store(`{"data":[{"id":"hidden"},{"id":"shared","owned_by":"upstream-b"},{"id":"new","owned_by":"upstream-c"}]}`)
	s.refreshHourlyChannels(ctx, false)
	got := storedChannelNamedB1(t, s, "gw")
	if len(got.Models) != 4 || got.Models[0].Name != "Local" || got.Models[1].OwnedBy != "upstream-b" || got.Models[2].Canonical != "manual" || got.Models[2].OwnedBy != "" || got.Models[3].Canonical != "new" || got.ProviderModels()[3].OwnedBy != "upstream-c" {
		t.Fatalf("reconciled models: %+v", got.Models)
	}
	in.Models = got.Models
	in.ModelPolicy.Discover.Refresh = "manual"
	if err := s.SaveChannel(ctx, in, nil); err != nil {
		t.Fatal(err)
	}
	count := calls.Load()
	s.refreshHourlyChannels(ctx, false)
	if calls.Load() != count {
		t.Fatal("manual discovery was polled")
	}
}

func TestDiscoveryOwnerIsOptionalDisplayMetadata(t *testing.T) {
	for _, raw := range []string{`42`, `{"bad":true}`, `"a\nb"`, `"\u202eevil"`, `"` + strings.Repeat("a", 129) + `"`} {
		m := discoveredModel{Canonical: "model", OwnedBy: json.RawMessage(raw)}.Model()
		if m.OwnedBy != "" || m.Canonical != "model" {
			t.Fatalf("unexpected owner for %s", raw)
		}
	}
}

func TestHourlyDiscoveryNeverEmptiesFixedChannel(t *testing.T) {
	s, _ := launcherTestService(t)
	var response atomic.Value
	response.Store(`{"data":[{"id":"selected"}]}`)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, response.Load())
	}))
	defer gateway.Close()
	in := proto.ChannelConfig{Name: "gw", BaseURL: gateway.URL, APIKey: "test-key",
		Endpoints:   []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed, Discover: &proto.ModelDiscover{Refresh: "hourly", Include: []string{"selected"}}}}
	if err := s.SaveChannel(t.Context(), in, nil); err != nil {
		t.Fatal(err)
	}
	response.Store(`{"data":[{"id":"unrelated"}]}`)
	if err := s.RefreshChannelModels(t.Context(), "gw", nil); err != errModelDiscovery {
		t.Fatalf("empty fixed channel: %v", err)
	}
	if got := storedChannelNamedB1(t, s, "gw"); len(got.Models) != 1 || got.Models[0].Canonical != "selected" {
		t.Fatal("lost fixed selection")
	}
}
