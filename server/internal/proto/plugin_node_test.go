package proto

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestPluginNodeHubCallParamsJSON(t *testing.T) {
	in := PluginNodeHubCall{
		Revision: 7,
		ID:       PluginNodeExtensionID("example-helper"),
		Method:   "kb.put_recording",
		Params:   PluginNodeHubCallParams(`{"id":"55555555-5555-4555-8555-555555555555"}`),
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"params":{"id":"55555555-5555-4555-8555-555555555555"}`) {
		t.Fatalf("expected raw JSON params, got %s", raw)
	}
	var out PluginNodeHubCall
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.Revision != in.Revision || out.ID != in.ID || out.Method != in.Method || !bytes.Equal(out.Params, in.Params) {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
	}

	omitted, err := json.Marshal(PluginNodeHubCall{ID: "example-helper", Method: "kb.owner"})
	if err != nil {
		t.Fatalf("marshal omitted: %v", err)
	}
	if strings.Contains(string(omitted), `"params"`) {
		t.Fatalf("expected empty params to be omitted, got %s", omitted)
	}
	emptyOmitted, err := json.Marshal(PluginNodeHubCall{ID: "example-helper", Method: "kb.owner", Params: PluginNodeHubCallParams{}})
	if err != nil {
		t.Fatalf("marshal empty slice: %v", err)
	}
	if strings.Contains(string(emptyOmitted), `"params"`) {
		t.Fatalf("expected zero-length params to be omitted, got %s", emptyOmitted)
	}
	if !PluginNodeHubMethod("kb.put_doc") || PluginNodeHubMethod("kb.extension_put_doc") {
		t.Fatalf("PluginNodeHubMethod allowlist mismatch for kb.put_doc")
	}
	for _, method := range []string{"kb.put_speaker_turns", "kb.read_recording_audio", "kb.ack_recording_audio", "kb.regenerate_recap"} {
		if !PluginNodeHubMethod(method) {
			t.Fatalf("PluginNodeHubMethod must relay %s", method)
		}
	}
	if PluginNodeHubMethod("kb.extension_ack_recording_audio") || PluginNodeHubMethod("kb.extension_put_speaker_turns") || PluginNodeHubMethod("kb.extension_regenerate_recap") {
		t.Fatal("the manager-attributed recording methods must not be node-relayed")
	}
}

func TestPluginNodeFieldTypes(t *testing.T) {
	var (
		prog  PluginNodeProgram
		ident PluginNodeIdentity
		chunk PluginNodePutChunk
		start PluginNodeStart
		state PluginNodeState
		call  PluginNodeCall
		renew PluginNodeRenew
		event PluginNodeEvent
		hub   PluginNodeHubCall
	)
	var (
		_ *PluginNodeExtensionID   = &prog.ID
		_ *PluginNodeStorageID     = &prog.StorageID
		_ *PluginNodeExtensionID   = &ident.ID
		_ *PluginNodeStorageID     = &ident.StorageID
		_ *PluginNodeUploadID      = &chunk.UploadID
		_ *PluginNodeExtensionID   = &start.ID
		_ *PluginNodeStorageID     = &start.StorageID
		_ *PluginNodeInitPayload   = &start.Init
		_ *PluginNodeExtensionID   = &state.ID
		_ *PluginNodeExtensionID   = &call.ID
		_ *PluginNodeCallParams    = &call.Params
		_ *[]PluginNodeExtensionID = &renew.IDs
		_ *PluginNodeExtensionID   = &event.ID
		_ *PluginNodeEventParams   = &event.Params
		_ *PluginNodeExtensionID   = &hub.ID
		_ *PluginNodeHubCallParams = &hub.Params
	)
	if got := PluginNodeExtensionID("example-helper").String(); got != "example-helper" {
		t.Fatalf("PluginNodeExtensionID.String() = %q, want %q", got, "example-helper")
	}
	if got := PluginNodeStorageID("legacy-slot").String(); got != "legacy-slot" {
		t.Fatalf("PluginNodeStorageID.String() = %q, want %q", got, "legacy-slot")
	}
	if got := PluginNodeUploadID("upload-123").String(); got != "upload-123" {
		t.Fatalf("PluginNodeUploadID.String() = %q, want %q", got, "upload-123")
	}
}

func TestPluginNodeStorageKey(t *testing.T) {
	for _, tc := range []struct {
		name      string
		id        PluginNodeExtensionID
		storageID PluginNodeStorageID
		want      string
	}{
		{name: "storage_id overrides id", id: "renamed-notes", storageID: "notes", want: "notes"},
		{name: "empty storage_id falls back to id", id: "notes", storageID: "", want: "notes"},
		{name: "both empty", id: "", storageID: "", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prog := PluginNodeProgram{ID: tc.id, StorageID: tc.storageID}
			if got := prog.StorageKey(); got != tc.want {
				t.Fatalf("PluginNodeProgram.StorageKey() = %q, want %q", got, tc.want)
			}
			start := PluginNodeStart{ID: tc.id, StorageID: tc.storageID}
			if got := start.StorageKey(); got != tc.want {
				t.Fatalf("PluginNodeStart.StorageKey() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPluginNodeWireJSONRoundTrip(t *testing.T) {
	t.Run("PluginNodeProgram", func(t *testing.T) {
		in := PluginNodeProgram{
			StorageID: "slot-a",
			Revision:  99,
			ID:        "ext-a",
			Version:   "1.2.3",
			Digest:    "abc123",
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out PluginNodeProgram
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out != in {
			t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
		}
		noSlot, err := json.Marshal(PluginNodeProgram{ID: "ext-a", Version: "1.2.3", Digest: "abc123"})
		if err != nil {
			t.Fatalf("marshal without storage_id: %v", err)
		}
		if strings.Contains(string(noSlot), `"storage_id"`) {
			t.Fatalf("expected empty storage_id omitted, got %s", noSlot)
		}
	})

	t.Run("PluginNodeIdentity", func(t *testing.T) {
		in := PluginNodeIdentity{
			InstalledAt: 100,
			Retired:     true,
			ID:          "ext-b",
			StorageID:   "slot-b",
			Revision:    200,
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out PluginNodeIdentity
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out != in {
			t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
		}
	})

	t.Run("PluginNodePutChunk", func(t *testing.T) {
		in := PluginNodePutChunk{
			UploadID: "up-42",
			Offset:   1024,
			Data:     []byte("chunk-bytes"),
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if !strings.Contains(string(raw), `"upload_id":"up-42"`) {
			t.Fatalf("expected upload_id field, got %s", raw)
		}
		var out PluginNodePutChunk
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.UploadID != in.UploadID || out.Offset != in.Offset || !bytes.Equal(out.Data, in.Data) {
			t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
		}
	})

	t.Run("PluginNodeState", func(t *testing.T) {
		in := PluginNodeState{
			Revision: 7,
			ID:       "ext-c",
			Version:  "2.0.0",
			State:    "lease_expired",
			Error:    "lease timed out",
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out PluginNodeState
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out != in {
			t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
		}
	})

	t.Run("PluginNodeRenew", func(t *testing.T) {
		in := PluginNodeRenew{
			IDs:          []PluginNodeExtensionID{"ext-1", "ext-2"},
			LeaseSeconds: 1800,
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		wantWire := `{"ids":["ext-1","ext-2"],"lease_seconds":1800}`
		if string(raw) != wantWire {
			t.Fatalf("marshal = %s, want %s", raw, wantWire)
		}
		var out PluginNodeRenew
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.LeaseSeconds != in.LeaseSeconds || len(out.IDs) != 2 || out.IDs[0] != "ext-1" || out.IDs[1] != "ext-2" {
			t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
		}
	})
}

func TestPluginNodePayloadJSONEdgeCases(t *testing.T) {
	t.Run("PluginNodeStart.Init", func(t *testing.T) {
		type legacyStart struct {
			ID      string          `json:"id"`
			Name    string          `json:"name"`
			Version string          `json:"version"`
			Command string          `json:"command"`
			RPC     bool            `json:"rpc"`
			Keep    string          `json:"keep"`
			Init    json.RawMessage `json:"init"`
		}
		cases := []struct {
			name    string
			payload PluginNodeInitPayload
			legacy  json.RawMessage
		}{
			{name: "nil", payload: nil, legacy: nil},
			{name: "explicit null", payload: PluginNodeInitPayload("null"), legacy: json.RawMessage("null")},
			{name: "empty object", payload: PluginNodeInitPayload("{}"), legacy: json.RawMessage("{}")},
			{name: "object payload", payload: PluginNodeInitPayload(`{"config":{"a":1},"secrets":{"k":"v"}}`), legacy: json.RawMessage(`{"config":{"a":1},"secrets":{"k":"v"}}`)},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := json.Marshal(PluginNodeStart{
					ID: "notes", Name: "Notes", Version: "1.0.0", Command: "node/helper", RPC: true, Keep: "lease", Init: tc.payload,
				})
				if err != nil {
					t.Fatalf("marshal typed: %v", err)
				}
				want, err := json.Marshal(legacyStart{
					ID: "notes", Name: "Notes", Version: "1.0.0", Command: "node/helper", RPC: true, Keep: "lease", Init: tc.legacy,
				})
				if err != nil {
					t.Fatalf("marshal legacy: %v", err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("wire mismatch:\n got: %s\nwant: %s", got, want)
				}
				var decoded PluginNodeStart
				if err := json.Unmarshal(got, &decoded); err != nil {
					t.Fatalf("unmarshal typed: %v", err)
				}
				var decodedLegacy legacyStart
				if err := json.Unmarshal(want, &decodedLegacy); err != nil {
					t.Fatalf("unmarshal legacy: %v", err)
				}
				if !bytes.Equal(decoded.Init, decodedLegacy.Init) {
					t.Fatalf("decoded Init = %q, want %q", decoded.Init, decodedLegacy.Init)
				}
			})
		}
		// Absent init field leaves Init nil.
		var absent PluginNodeStart
		if err := json.Unmarshal([]byte(`{"id":"notes","version":"1.0.0"}`), &absent); err != nil {
			t.Fatalf("unmarshal absent init: %v", err)
		}
		if absent.Init != nil {
			t.Fatalf("expected nil Init when absent, got %q", absent.Init)
		}
	})

	t.Run("PluginNodeCall.Params", func(t *testing.T) {
		type legacyCall struct {
			ID     string          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params,omitempty"`
		}
		cases := []struct {
			name       string
			payload    PluginNodeCallParams
			legacy     json.RawMessage
			wantOmit   bool
			wantRawStr string
		}{
			{name: "nil omitted", payload: nil, legacy: nil, wantOmit: true},
			{name: "empty slice omitted", payload: PluginNodeCallParams{}, legacy: json.RawMessage{}, wantOmit: true},
			{name: "explicit null preserved", payload: PluginNodeCallParams("null"), legacy: json.RawMessage("null"), wantRawStr: "null"},
			{name: "empty object preserved", payload: PluginNodeCallParams("{}"), legacy: json.RawMessage("{}"), wantRawStr: "{}"},
			{name: "string value preserved", payload: PluginNodeCallParams(`"hi"`), legacy: json.RawMessage(`"hi"`), wantRawStr: `"hi"`},
			{name: "object preserved", payload: PluginNodeCallParams(`{"a":1}`), legacy: json.RawMessage(`{"a":1}`), wantRawStr: `{"a":1}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := json.Marshal(PluginNodeCall{ID: "notes", Method: "demo.echo", Params: tc.payload})
				if err != nil {
					t.Fatalf("marshal typed: %v", err)
				}
				want, err := json.Marshal(legacyCall{ID: "notes", Method: "demo.echo", Params: tc.legacy})
				if err != nil {
					t.Fatalf("marshal legacy: %v", err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("wire mismatch:\n got: %s\nwant: %s", got, want)
				}
				if tc.wantOmit && strings.Contains(string(got), `"params"`) {
					t.Fatalf("expected params omitted, got %s", got)
				}
				var decoded PluginNodeCall
				if err := json.Unmarshal(got, &decoded); err != nil {
					t.Fatalf("unmarshal typed: %v", err)
				}
				if tc.wantOmit {
					if decoded.Params != nil {
						t.Fatalf("expected nil Params after round-trip, got %q", decoded.Params)
					}
				} else if string(decoded.Params) != tc.wantRawStr {
					t.Fatalf("decoded Params = %q, want %q", decoded.Params, tc.wantRawStr)
				}
			})
		}
	})

	t.Run("PluginNodeEvent.Params", func(t *testing.T) {
		type legacyEvent struct {
			Revision int64           `json:"identity_revision,omitempty"`
			ID       string          `json:"id"`
			Event    string          `json:"event"`
			Params   json.RawMessage `json:"params,omitempty"`
		}
		cases := []struct {
			name       string
			payload    PluginNodeEventParams
			legacy     json.RawMessage
			wantOmit   bool
			wantRawStr string
		}{
			{name: "nil omitted", payload: nil, legacy: nil, wantOmit: true},
			{name: "empty slice omitted", payload: PluginNodeEventParams{}, legacy: json.RawMessage{}, wantOmit: true},
			{name: "explicit null preserved", payload: PluginNodeEventParams("null"), legacy: json.RawMessage("null"), wantRawStr: "null"},
			{name: "empty object preserved", payload: PluginNodeEventParams("{}"), legacy: json.RawMessage("{}"), wantRawStr: "{}"},
			{name: "object preserved", payload: PluginNodeEventParams(`{"dir":"/tmp/x"}`), legacy: json.RawMessage(`{"dir":"/tmp/x"}`), wantRawStr: `{"dir":"/tmp/x"}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := json.Marshal(PluginNodeEvent{Revision: 3, ID: "notes", Event: "notes.ready", Params: tc.payload})
				if err != nil {
					t.Fatalf("marshal typed: %v", err)
				}
				want, err := json.Marshal(legacyEvent{Revision: 3, ID: "notes", Event: "notes.ready", Params: tc.legacy})
				if err != nil {
					t.Fatalf("marshal legacy: %v", err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("wire mismatch:\n got: %s\nwant: %s", got, want)
				}
				if tc.wantOmit && strings.Contains(string(got), `"params"`) {
					t.Fatalf("expected params omitted, got %s", got)
				}
				var decoded PluginNodeEvent
				if err := json.Unmarshal(got, &decoded); err != nil {
					t.Fatalf("unmarshal typed: %v", err)
				}
				if tc.wantOmit {
					if decoded.Params != nil {
						t.Fatalf("expected nil Params after round-trip, got %q", decoded.Params)
					}
				} else if string(decoded.Params) != tc.wantRawStr {
					t.Fatalf("decoded Params = %q, want %q", decoded.Params, tc.wantRawStr)
				}
			})
		}

		// Map relay compatibility (as forwarded by extmgr/extension_nodes.go node.event).
		for _, tc := range []struct {
			name   string
			params PluginNodeEventParams
			want   string
		}{
			{name: "nil in map", params: nil, want: `{"params":null}`},
			{name: "null in map", params: PluginNodeEventParams("null"), want: `{"params":null}`},
			{name: "empty object in map", params: PluginNodeEventParams("{}"), want: `{"params":{}}`},
		} {
			b, err := json.Marshal(map[string]any{"params": tc.params})
			if err != nil {
				t.Fatalf("%s: marshal: %v", tc.name, err)
			}
			if string(b) != tc.want {
				t.Fatalf("%s: got %s, want %s", tc.name, b, tc.want)
			}
		}
	})
}

func TestPluginNodeCallProgramMatchesOptionalRevisionFence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		call     PluginNodeCall
		version  string
		revision int64
		want     bool
	}{
		{"ordinary call has no fence", PluginNodeCall{Method: "op.vaults"}, "0.4.10", 41, true},
		{"same release", PluginNodeCall{Method: "op.authorize", Version: "0.4.11", Revision: 42}, "0.4.11", 42, true},
		{"old version", PluginNodeCall{Method: "op.authorize", Version: "0.4.11"}, "0.4.10", 42, false},
		{"old revision", PluginNodeCall{Method: "op.authorize", Revision: 42}, "0.4.11", 41, false},
		{"either field is enough to reject", PluginNodeCall{Method: "op.authorize", Version: "0.4.11", Revision: 42}, "0.4.11", 41, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.call.ProgramMatches(tc.version, tc.revision); got != tc.want {
				t.Fatalf("ProgramMatches(%q, %d) = %t, want %t", tc.version, tc.revision, got, tc.want)
			}
		})
	}
}
